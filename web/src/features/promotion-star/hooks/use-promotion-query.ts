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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { createContext, useContext } from 'react'

import {
  getServerErrorSources,
  getServerErrorStatus,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { canViewPromotion } from '../lib/access'
import type { PromotionScope } from '../types'

export interface PromotionAccessContext {
  actorId: number
  scope: PromotionScope
  deny: () => void
}

export const AccessContext = createContext<PromotionAccessContext | null>(null)

export function usePromotionAccess(): PromotionAccessContext {
  const access = useContext(AccessContext)
  if (!access) {
    throw new Error('Promotion queries require a capability boundary')
  }
  return access
}

export function isPromotionBatchAccessDenied(error: unknown): boolean {
  return (
    getServerErrorStatus(error) === 403 &&
    getServerErrorSources(error).some(
      (source) =>
        isAxiosError<{ code?: string }>(source) &&
        source.response?.status === 403 &&
        source.response.data?.code === 'PROMOTION_STAR_BATCH_ACCESS_DENIED'
    )
  )
}

export function usePromotionQuery<T>(
  key: readonly unknown[],
  query: (signal: AbortSignal) => Promise<T>,
  enabled = true,
  options: { batchAccessId?: number } = {}
) {
  const access = usePromotionAccess()
  const client = useQueryClient()
  const queryKey = ['promotion-star', access.actorId, access.scope, ...key]
  return useQuery({
    queryKey,
    queryFn: async ({ signal, queryKey: activeKey }) => {
      const user = useAuthStore.getState().auth.user
      if (
        user?.id !== access.actorId ||
        !canViewPromotion(user, access.scope)
      ) {
        throw new DOMException('Permission changed', 'AbortError')
      }
      try {
        const data = await query(signal)
        const current = useAuthStore.getState().auth.user
        if (
          signal.aborted ||
          current?.id !== access.actorId ||
          !canViewPromotion(current, access.scope)
        ) {
          throw new DOMException('Permission changed', 'AbortError')
        }
        return data
      } catch (error) {
        if (signal.aborted) throw error
        const status = getServerErrorStatus(error)
        if (
          access.scope === 'admin' &&
          options.batchAccessId !== undefined &&
          isPromotionBatchAccessDenied(error)
        ) {
          const pages = client.getQueryCache().findAll({
            queryKey: [
              'promotion-star',
              access.actorId,
              access.scope,
              'review-batch',
              options.batchAccessId,
            ],
          })
          for (const page of pages) {
            // Cancellation can restore old data, so cancel before erasing it.
            if (page.queryKey !== activeKey) {
              void page.cancel({ revert: true })
            }
            if (page.getObserversCount() === 0 && page.queryKey !== activeKey) {
              client.getQueryCache().remove(page)
              continue
            }
            // Preserve active observers and the denial so Retry cannot remount-loop.
            page.setState({
              data: undefined,
              dataUpdatedAt: 0,
              error: error as Error,
              status: 'error',
            })
          }
        } else if (status === 403 || status === 401) {
          access.deny()
        }
        throw error
      }
    },
    enabled,
    retry: false,
    gcTime: 0,
    refetchOnWindowFocus: 'always',
  })
}
