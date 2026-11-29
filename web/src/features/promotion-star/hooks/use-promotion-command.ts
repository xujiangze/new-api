/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  useSecureVerification,
  type VerificationOperation,
} from '@/features/auth/secure-verification'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'
import {
  getServerErrorSources,
  getServerErrorStatus,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { executePromotionCommand } from '../api'
import { canViewPromotion } from '../lib/access'
import type { PromotionCommandResult, PromotionWriteCommand } from '../types'
import { usePromotionAccess } from './use-promotion-query'

export function usePromotionCommand() {
  const { t } = useTranslation()
  const access = usePromotionAccess()
  const client = useQueryClient()
  const verification = useSecureVerification()
  const cancelVerification = verification.cancel
  const operation = useRef<AbortController | null>(null)
  const [busy, setBusy] = useState(false)
  const mutation = useMutation({
    mutationFn: (input: {
      command: PromotionWriteCommand
      proof: string
      signal: AbortSignal
    }) => executePromotionCommand(input.command, input.proof, input.signal),
    retry: false,
    gcTime: 0,
    meta: { errorToast: false },
  })

  const cancel = useCallback(() => {
    operation.current?.abort()
    operation.current = null
    cancelVerification()
    setBusy(false)
  }, [cancelVerification])

  useEffect(() => {
    const unsubscribe = useAuthStore.subscribe((state) => {
      if (
        state.auth.user?.id !== access.actorId ||
        !canViewPromotion(state.auth.user, 'admin')
      ) {
        cancel()
      }
    })
    return () => {
      unsubscribe()
      operation.current?.abort()
      operation.current = null
      cancelVerification()
    }
  }, [access.actorId, cancel, cancelVerification])

  const submit = async (
    command: PromotionWriteCommand,
    onResult?: (result: PromotionCommandResult) => void,
    onFailure?: (error: AuthOperationError) => void
  ): Promise<boolean> => {
    const user = useAuthStore.getState().auth.user
    if (
      operation.current ||
      user?.id !== access.actorId ||
      !canViewPromotion(user, 'admin')
    ) {
      return false
    }
    const current = new AbortController()
    operation.current = current
    setBusy(true)
    let request: VerificationOperation
    if (command.action === 'review_batch') {
      request = {
        scope: 'admin.promotion_star.review_batch',
        context: { batch_id: command.batch_id, ...command.payload },
      }
    } else if (command.action === 'auto_review') {
      request = {
        scope: 'admin.promotion_star.auto_review',
        context: { user_id: command.user_id, ...command.payload },
      }
    } else if (command.action === 'review') {
      request = {
        scope: 'admin.promotion_star.review',
        context: { event_key: command.event_key, ...command.payload },
      }
    } else if (command.action === 'adjust') {
      request = {
        scope: 'admin.promotion_star.adjust',
        context: { user_id: command.user_id, ...command.payload },
      }
    } else if (command.action === 'suspend') {
      request = {
        scope: 'admin.promotion_star.suspend',
        context: { user_id: command.user_id, ...command.payload },
      }
    } else {
      request = {
        scope:
          command.action === 'grant'
            ? 'admin.promotion_star.grant'
            : 'admin.promotion_star.rate',
        context: { user_id: command.user_id, ...command.payload },
      }
    }
    try {
      const proof = await verification.requestVerification({
        ...request,
        title: t('Verify Promotion Star change'),
        description:
          command.action === 'review_batch'
            ? t(
                'Authorize only the frozen records in batch {{id}}. Confirmation queues commission processing; it does not pay wallet funds.',
                { id: command.batch_id }
              )
            : t(
                'Confirm the exact change for user {{id}}. This does not transfer wallet funds.',
                { id: command.user_id }
              ),
      })
      const actor = useAuthStore.getState().auth.user
      if (
        !proof ||
        operation.current !== current ||
        current.signal.aborted ||
        actor?.id !== access.actorId ||
        !canViewPromotion(actor, 'admin')
      ) {
        return false
      }
      const result = await mutation.mutateAsync({
        command,
        proof: proof.proof_token,
        signal: current.signal,
      })
      const after = useAuthStore.getState().auth.user
      if (
        operation.current !== current ||
        current.signal.aborted ||
        after?.id !== access.actorId ||
        !canViewPromotion(after, 'admin')
      ) {
        return false
      }
      onResult?.(result)
      await client.invalidateQueries({
        queryKey: ['promotion-star', access.actorId],
      })
      if (operation.current !== current || current.signal.aborted) return false
      if (command.action !== 'review_batch') {
        toast.success(t('Promotion Star change saved'))
      }
      return true
    } catch (error) {
      const safeError = AuthOperationError.from(error)
      const code =
        safeError.code ??
        getServerErrorSources(error).find(
          (source) => typeof source.code === 'string'
        )?.code
      const authError =
        typeof code === 'string' && !safeError.code
          ? new AuthOperationError(safeError.message, code, {
              cause: safeError,
            })
          : safeError
      const revoked = [
        'PROMOTION_STAR_FORBIDDEN',
        'AUTH_SESSION_REQUIRED',
        'AUTH_SESSION_INVALID',
        'AUTH_SESSION_REVOKED',
        'AUTH_INSUFFICIENT_PRIVILEGE',
        'SECURITY_ACTION_FORBIDDEN',
      ].includes(authError.code ?? '')
      const status = getServerErrorStatus(error)
      if (
        operation.current === current &&
        !current.signal.aborted &&
        (status === 401 || (status === 403 && revoked))
      ) {
        access.deny()
      }
      if (operation.current === current && !current.signal.aborted) {
        onFailure?.(authError)
        handleServerError(authError)
      }
      return false
    } finally {
      // Proofs and private evidence must not remain in a completed mutation cache.
      mutation.reset()
      if (operation.current === current) {
        operation.current = null
        setBusy(false)
      }
    }
  }
  return { submit, busy, verification, cancel }
}
