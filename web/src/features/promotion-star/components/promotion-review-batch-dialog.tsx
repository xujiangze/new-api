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
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import type { ColumnDef } from '@tanstack/react-table'
import { useEffect, useId, useRef, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import { TruncatedCell } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Textarea } from '@/components/ui/textarea'
import { SecureVerificationDialog } from '@/features/auth/secure-verification'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'
import { getServerErrorStatus } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { getPromotionReviewBatch, previewPromotionReviewBatch } from '../api'
import { usePromotionCommand } from '../hooks/use-promotion-command'
import {
  isPromotionBatchAccessDenied,
  usePromotionAccess,
  usePromotionQuery,
} from '../hooks/use-promotion-query'
import { canViewPromotion } from '../lib/access'
import { promotionTime } from '../lib/format'
import type {
  PromotionReviewBatchAction,
  PromotionReviewBatchHeader,
  PromotionReviewBatchInput,
  PromotionReviewBatchItem,
  PromotionReviewBatchSelection,
} from '../types'
import { PromotionAmount } from './promotion-amount'
import { PromotionTable } from './promotion-table'

const batchReasonSchema = z.object({
  reason: z
    .string()
    .trim()
    .min(1, 'A public reason is required')
    .max(500, 'Use at most 500 characters'),
})

type PromotionReviewBatchDialogProps = {
  onClose: () => void
  onBatchCreated?: (batchId: number | undefined) => void
} & (
  | {
      selection: PromotionReviewBatchSelection
      count: number
      action: PromotionReviewBatchAction
      batchId?: never
    }
  | { batchId: number; selection?: never; count?: never; action?: never }
)

export function PromotionReviewBatchDialog(
  props: PromotionReviewBatchDialogProps
) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const formId = useId()
  const access = usePromotionAccess()
  const client = useQueryClient()
  const command = usePromotionCommand()
  const cancelCommand = command.cancel
  const previewController = useRef<AbortController | null>(null)
  const [createdBatchId, setCreatedBatchId] = useState<number | undefined>()
  const [snapshot, setSnapshot] = useState<PromotionReviewBatchHeader | null>(
    null
  )
  const [pagination, setPagination] = useState({ pageIndex: 0, pageSize: 20 })
  const [confirming, setConfirming] = useState(false)
  const [interrupted, setInterrupted] = useState(false)
  const [expiredSnapshot, setExpiredSnapshot] = useState<number | null>(null)
  const preview = useMutation({
    mutationFn: (input: {
      data: PromotionReviewBatchInput
      signal: AbortSignal
    }) => previewPromotionReviewBatch(input.data, input.signal),
    retry: false,
    gcTime: 0,
    meta: { errorToast: false },
  })
  const form = useForm<z.infer<typeof batchReasonSchema>>({
    resolver: zodResolver(batchReasonSchema),
    defaultValues: { reason: '' },
  })
  const params = { p: pagination.pageIndex + 1, page_size: pagination.pageSize }
  const batchId = props.batchId ?? createdBatchId
  const creating = batchId === undefined && props.selection !== undefined
  const query = usePromotionQuery(
    ['review-batch', batchId, params],
    (signal) => {
      if (batchId === undefined) {
        throw new Error('A review snapshot is required')
      }
      return getPromotionReviewBatch(batchId, params, signal)
    },
    batchId !== undefined,
    { batchAccessId: batchId }
  )
  const batchAccessDenied = isPromotionBatchAccessDenied(query.error)
  const header = batchAccessDenied ? null : (query.data?.batch ?? snapshot)
  const expired =
    header !== null &&
    header.authorized_at_ms === 0 &&
    (header.expires_at_ms <= Date.now() || expiredSnapshot === header.id)
  const canExecute =
    header !== null &&
    !expired &&
    !query.isFetching &&
    !query.isError &&
    !command.busy &&
    header.status !== 'running' &&
    header.status !== 'completed' &&
    header.remaining_count > 0
  let title = t('Review batch details')
  const batchAction = header?.action ?? (creating ? props.action : undefined)
  if (batchAction === 'confirm') title = t('Bulk reconciliation confirmation')
  if (batchAction === 'exclude') title = t('Bulk commission exclusion')
  const statusLabels = {
    preview: t('Review snapshot'),
    running: t('Review execution is running'),
    paused: t('Review execution paused'),
    completed: t('Review execution finished'),
  }
  const resultLabels = {
    pending: t('Not attempted'),
    success: t('Succeeded'),
    skip: t('Skipped'),
    fail: t('Failed'),
  }
  const resultReasons: Record<string, string> = {
    snapshot_changed: t('The event changed after preview'),
    realtime: t('Realtime wallet debits require reconciliation'),
    unsettled: t('Settlement is not confirmed'),
    original_unsettled: t('The original event is not settled'),
    refund_exceeded: t('The refund exceeds the original confirmed amount'),
    not_eligible: t('The event is not eligible for this action'),
    applied: t('The review decision was applied'),
    event_missing: t('The original event is no longer available'),
  }
  const stateLabels: Record<string, string> = {
    pending: t('Processing'),
    processed: t('Processed'),
    ignored: t('Excluded'),
    review: t('Pending review'),
    provisional: t('Awaiting settlement'),
  }

  const sourceLabels: Record<string, string> = {
    wallet_usage: t('Wallet consumption'),
    subscription_balance: t('Subscription balance'),
  }
  const kindLabels: Record<string, string> = {
    consumption: t('Consumption'),
    refund: t('Refund'),
  }
  const filterLabels: Record<string, string> = {
    user_id: t('Promoter user ID'),
    invitee_user_id: t('Invitee user ID'),
    start_date: t('Start date'),
    end_date: t('End date'),
    kind: t('Kind'),
    source: t('Source'),
    state: t('Status'),
    reason: t('Review reason'),
  }
  const filterReasonLabels: Record<string, string> = {
    batch_update: t('Batch wallet update requires review'),
    settlement_unconfirmed: t('Settlement unconfirmed'),
    reservation_unconfirmed: t('Wallet reservation unconfirmed'),
    realtime: t('Realtime wallet debit'),
    original_in_review: t('Original event requires review'),
    unknown: t('Other review reason'),
  }

  useEffect(() => () => previewController.current?.abort(), [])
  useEffect(() => {
    if (!batchAccessDenied) return
    setSnapshot(null)
    setConfirming(false)
    previewController.current?.abort()
    cancelCommand()
  }, [batchAccessDenied, cancelCommand])
  const headerId = header?.id
  const headerExpiresAt = header?.expires_at_ms
  const headerAuthorizedAt = header?.authorized_at_ms
  useEffect(() => {
    if (
      headerId === undefined ||
      headerExpiresAt === undefined ||
      headerAuthorizedAt !== 0
    ) {
      return
    }
    const timer = window.setTimeout(
      () => setExpiredSnapshot(headerId),
      Math.max(0, headerExpiresAt - Date.now())
    )
    return () => window.clearTimeout(timer)
  }, [headerId, headerExpiresAt, headerAuthorizedAt])

  const columns: ColumnDef<PromotionReviewBatchItem>[] = [
    {
      accessorKey: 'event_id',
      header: t('Event ID'),
      cell: ({ row }) => formatNumber(row.original.event_id, locale),
      meta: { label: t('Event ID'), mobileTitle: true },
    },
    {
      accessorKey: 'user_id',
      header: t('Promoter user ID'),
      cell: ({ row }) => formatNumber(row.original.user_id, locale),
      meta: { label: t('Promoter user ID') },
    },
    {
      accessorKey: 'invitee_user_id',
      header: t('Invitee'),
      cell: ({ row }) => formatNumber(row.original.invitee_user_id, locale),
      meta: { label: t('Invitee') },
    },
    {
      accessorKey: 'kind',
      header: t('Kind'),
      cell: ({ row }) => kindLabels[row.original.kind] ?? t('Unknown'),
      meta: { label: t('Kind') },
    },
    {
      accessorKey: 'source',
      header: t('Source'),
      cell: ({ row }) => sourceLabels[row.original.source] ?? t('Unknown'),
      meta: { label: t('Source') },
    },
    {
      accessorKey: 'state',
      header: t('Status'),
      cell: ({ row }) => stateLabels[row.original.state] ?? t('Unknown'),
      meta: { label: t('Status') },
    },
    {
      accessorKey: 'settled_at_ms',
      header: t('Settlement time'),
      cell: ({ row }) => promotionTime(row.original.settled_at_ms, locale),
      meta: { label: t('Settlement time') },
    },
    {
      accessorKey: 'quota',
      header: t('Amount'),
      cell: ({ row }) => <PromotionAmount value={row.original.quota} />,
      meta: { label: t('Amount') },
    },
    {
      accessorKey: 'eligible',
      header: t('Preview eligibility'),
      cell: ({ row }) =>
        row.original.eligible ? t('Eligible') : t('Will skip'),
      meta: { label: t('Preview eligibility') },
    },
    {
      accessorKey: 'result',
      header: t('Review result'),
      cell: ({ row }) => resultLabels[row.original.result] ?? t('Unknown'),
      meta: { label: t('Review result') },
    },
    {
      accessorKey: 'result_state',
      header: t('Resulting event state'),
      cell: ({ row }) => stateLabels[row.original.result_state] ?? '—',
      meta: { label: t('Resulting event state') },
    },
    {
      id: 'result_reason',
      header: t('Result reason'),
      cell: ({ row }) => {
        const code = row.original.result_code || row.original.ineligible_reason
        return (
          <TruncatedCell className='max-w-64'>
            {code ? (resultReasons[code] ?? t('Unknown review result')) : '—'}
          </TruncatedCell>
        )
      },
      meta: { label: t('Result reason') },
    },
  ]

  const stopAndRefresh = () => {
    command.cancel()
    setConfirming(false)
    setInterrupted(true)
    void query.refetch()
  }

  return (
    <>
      <Dialog
        open={!confirming && !command.verification.isActive}
        onOpenChange={(open) => {
          if (!open && !command.busy && !preview.isPending) props.onClose()
        }}
        title={title}
        description={t(
          'Preview freezes the matching records for ten minutes. New records are not added to this batch.'
        )}
        contentClassName='sm:max-w-5xl'
        showCloseButton={!command.busy && !preview.isPending}
        footer={
          <>
            <Button
              variant='outline'
              disabled={command.busy}
              onClick={props.onClose}
            >
              {creating ? t('Cancel') : t('Close')}
            </Button>
            {creating && props.selection ? (
              <Button
                type='submit'
                form={formId}
                disabled={
                  preview.isPending || props.count < 1 || props.count > 1000
                }
              >
                {preview.isPending
                  ? t('Creating preview...')
                  : t('Create batch preview')}
              </Button>
            ) : (
              <>
                <Button
                  variant='outline'
                  disabled={query.isFetching || command.busy}
                  onClick={() => void query.refetch()}
                >
                  {t('Refresh batch results')}
                </Button>
                {(expired || header?.status === 'completed') && (
                  <Button
                    variant='outline'
                    onClick={() => {
                      if (!props.selection) {
                        props.onClose()
                        return
                      }
                      props.onBatchCreated?.(undefined)
                      setCreatedBatchId(undefined)
                      setSnapshot(null)
                      setPagination({ pageIndex: 0, pageSize: 20 })
                      setInterrupted(false)
                    }}
                  >
                    {t('Create another preview')}
                  </Button>
                )}
                <Button
                  disabled={!canExecute}
                  onClick={() => setConfirming(true)}
                >
                  {header?.status === 'paused'
                    ? t('Resume with verification')
                    : t('Review batch execution')}
                </Button>
              </>
            )}
          </>
        }
      >
        {creating && props.selection && (
          <div className='space-y-4'>
            <p className='font-medium'>
              {props.selection.selection === 'filter'
                ? t('All filtered records: {{total}}', {
                    total: formatNumber(props.count, locale),
                  })
                : t('Selected records on this page: {{total}}', {
                    total: formatNumber(props.count, locale),
                  })}
            </p>
            {props.selection.selection === 'filter' && (
              <dl className='grid gap-2 text-sm sm:grid-cols-2'>
                {Object.entries(props.selection.filters)
                  .filter(([, value]) => value !== undefined)
                  .map(([key, value]) => {
                    let label = String(value)
                    if (typeof value === 'number') {
                      label = formatNumber(value, locale)
                    }
                    if (key === 'kind') {
                      label = kindLabels[String(value)] ?? t('Unknown')
                    }
                    if (key === 'source') {
                      label = sourceLabels[String(value)] ?? t('Unknown')
                    }
                    if (key === 'state') {
                      label = stateLabels[String(value)] ?? t('Unknown')
                    }
                    if (key === 'reason') {
                      label = filterReasonLabels[String(value)] ?? t('Unknown')
                    }
                    return (
                      <div key={key}>
                        <dt className='text-muted-foreground'>
                          {filterLabels[key] ?? key}
                        </dt>
                        <dd className='break-words'>{label}</dd>
                      </div>
                    )
                  })}
              </dl>
            )}
            <Alert>
              <AlertDescription>
                {t(
                  'Ineligible records are included in the preview and skipped individually. No amount or settlement time is rewritten.'
                )}
              </AlertDescription>
            </Alert>
            {props.count > 1000 && (
              <p role='alert' className='text-destructive text-sm'>
                {t(
                  'A batch can contain at most 1,000 records. Narrow the filters before previewing.'
                )}
              </p>
            )}
            <Form {...form}>
              <form
                id={formId}
                className='space-y-4'
                onSubmit={form.handleSubmit(async (values) => {
                  if (
                    !props.selection ||
                    props.action === undefined ||
                    props.count === undefined
                  ) {
                    return
                  }
                  const actor = useAuthStore.getState().auth.user
                  if (
                    previewController.current ||
                    props.count < 1 ||
                    props.count > 1000 ||
                    actor?.id !== access.actorId ||
                    !canViewPromotion(actor, 'admin')
                  ) {
                    return
                  }
                  const current = new AbortController()
                  previewController.current = current
                  try {
                    const result = await preview.mutateAsync({
                      data: {
                        ...structuredClone(props.selection),
                        action: props.action,
                        reason: values.reason,
                      },
                      signal: current.signal,
                    })
                    const after = useAuthStore.getState().auth.user
                    if (
                      current.signal.aborted ||
                      after?.id !== access.actorId ||
                      !canViewPromotion(after, 'admin')
                    ) {
                      return
                    }
                    client.setQueryData(
                      [
                        'promotion-star',
                        access.actorId,
                        'admin',
                        'review-batch',
                        result.batch.id,
                        { p: result.p, page_size: result.page_size },
                      ],
                      result
                    )
                    if (props.onBatchCreated) {
                      props.onBatchCreated(result.batch.id)
                      return
                    }
                    setCreatedBatchId(result.batch.id)
                    setSnapshot(result.batch)
                    setPagination({
                      pageIndex: result.p - 1,
                      pageSize: result.page_size,
                    })
                  } catch (error) {
                    if (current.signal.aborted) return
                    const status = getServerErrorStatus(error)
                    if (status === 403 || status === 401) access.deny()
                    handleServerError(AuthOperationError.from(error))
                  } finally {
                    preview.reset()
                    if (previewController.current === current) {
                      previewController.current = null
                    }
                  }
                })}
              >
                <FormField
                  control={form.control}
                  name='reason'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Review reason')}</FormLabel>
                      <FormControl>
                        <Textarea
                          {...field}
                          maxLength={500}
                          rows={3}
                          readOnly={preview.isPending}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </form>
            </Form>
          </div>
        )}
        {!creating && !header && query.isPending && <LoadingState />}
        {!creating && !header && query.isError && (
          <ErrorState
            title={t('Failed to load Promotion Star data')}
            onRetry={() => void query.refetch()}
          />
        )}
        {!creating && header && (
          <div className='space-y-4'>
            <div className='flex flex-wrap items-center justify-between gap-2'>
              <p role='status' className='font-medium'>
                {statusLabels[header.status]}
              </p>
              <div className='flex items-center gap-1 text-sm'>
                {t('Batch {{id}}', { id: formatNumber(header.id, locale) })}
                <CopyButton
                  value={String(header.id)}
                  aria-label={t('Copy batch ID')}
                />
              </div>
            </div>
            <dl className='grid gap-3 text-sm sm:grid-cols-3'>
              {[
                { label: t('Frozen records'), value: header.total },
                {
                  label: t('Eligible records'),
                  value: header.eligible_count,
                },
                {
                  label: t('Ineligible records'),
                  value: header.ineligible_count,
                },
                { label: t('Succeeded'), value: header.success_count },
                { label: t('Skipped'), value: header.skip_count },
                { label: t('Failed'), value: header.fail_count },
                { label: t('Not attempted'), value: header.remaining_count },
              ].map((item) => (
                <div key={item.label}>
                  <dt className='text-muted-foreground'>{item.label}</dt>
                  <dd>{formatNumber(item.value, locale)}</dd>
                </div>
              ))}
              <div>
                <dt className='text-muted-foreground'>
                  {t('Selected consumption basis')}
                </dt>
                <dd>
                  <PromotionAmount value={header.consumption_quota} />
                </dd>
              </div>
              <div>
                <dt className='text-muted-foreground'>
                  {t('Selected refund basis')}
                </dt>
                <dd>
                  <PromotionAmount value={header.refund_quota} />
                </dd>
              </div>
              <div>
                <dt className='text-muted-foreground'>
                  {t('Preview expires')}
                </dt>
                <dd>{promotionTime(header.expires_at_ms, locale)}</dd>
              </div>
              <div className='sm:col-span-3'>
                <dt className='text-muted-foreground'>{t('Review reason')}</dt>
                <dd className='break-words whitespace-pre-wrap'>
                  {header.reason}
                </dd>
              </div>
            </dl>
            {(expired || interrupted) && (
              <Alert>
                <AlertDescription>
                  {expired
                    ? t('This batch preview has expired. Create a new preview.')
                    : t(
                        'The request stopped locally. Some records may have completed on the server. Refresh the results before resuming.'
                      )}
                </AlertDescription>
              </Alert>
            )}
            <p className='text-muted-foreground text-sm'>
              {t(
                'Selected basis totals include ineligible records. They are not commission totals or wallet payouts.'
              )}
            </p>
            {header.action === 'confirm' && (
              <p className='text-muted-foreground text-sm'>
                {t(
                  'Successful confirmations queue commission processing. A pending event is not yet processed and no wallet payout is made.'
                )}
              </p>
            )}
            {header.status === 'completed' &&
              (header.fail_count > 0 || header.skip_count > 0) && (
                <p role='alert' className='text-sm'>
                  {t(
                    'The batch finished with skipped or failed records. Review each outcome below.'
                  )}
                </p>
              )}
            <PromotionTable
              columns={columns}
              page={query.data}
              pagination={pagination}
              onPaginationChange={setPagination}
              loading={query.isPending}
              fetching={query.isFetching}
              error={query.isError}
              onRetry={() => void query.refetch()}
            />
          </div>
        )}
      </Dialog>
      <ConfirmDialog
        open={confirming && !command.verification.isActive}
        onOpenChange={(open) => {
          if (!open && !command.busy) setConfirming(false)
        }}
        title={title}
        desc={t(
          'One verification authorizes only this frozen snapshot, action and reason. Changed or ineligible records are skipped.'
        )}
        confirmText={t('Verify and execute batch')}
        destructive={header?.action === 'exclude'}
        isLoading={command.busy}
        disabled={!canExecute}
        handleConfirm={() => {
          if (
            !header ||
            !canExecute ||
            (header.authorized_at_ms === 0 &&
              header.expires_at_ms <= Date.now())
          ) {
            return
          }
          void command.submit(
            {
              action: 'review_batch',
              batch_id: header.id,
              payload: {
                snapshot_hash: header.snapshot_hash,
                action: header.action,
                reason: header.reason,
              },
            },
            (result) => {
              if (!result || !('batch' in result)) return
              client.setQueryData(
                [
                  'promotion-star',
                  access.actorId,
                  'admin',
                  'review-batch',
                  result.batch.id,
                  { p: result.p, page_size: result.page_size },
                ],
                result
              )
              setSnapshot(result.batch)
              setPagination({
                pageIndex: result.p - 1,
                pageSize: result.page_size,
              })
              setInterrupted(false)
              setConfirming(false)
            },
            (error) => {
              if (error.code !== 'PROMOTION_STAR_BATCH_EXPIRED') return
              setExpiredSnapshot(header.id)
              setConfirming(false)
              void query.refetch()
            }
          )
        }}
      >
        {header && (
          <dl className='space-y-2 text-sm break-words'>
            <div>
              <dt className='text-muted-foreground'>{t('Frozen records')}</dt>
              <dd>{formatNumber(header.total, locale)}</dd>
            </div>
            <div>
              <dt className='text-muted-foreground'>{t('Action')}</dt>
              <dd>
                {header.action === 'confirm'
                  ? t('Confirm reconciliation')
                  : t('Exclude from commission')}
              </dd>
            </div>
            <div>
              <dt className='text-muted-foreground'>{t('Snapshot hash')}</dt>
              <dd className='flex items-start gap-1 font-mono text-xs'>
                <span className='min-w-0 break-all'>
                  {header.snapshot_hash}
                </span>
                <CopyButton
                  value={header.snapshot_hash}
                  aria-label={t('Copy snapshot hash')}
                />
              </dd>
            </div>
            <div>
              <dt className='text-muted-foreground'>{t('Review reason')}</dt>
              <dd className='whitespace-pre-wrap'>{header.reason}</dd>
            </div>
          </dl>
        )}
        {command.busy && !command.verification.isActive && (
          <Button variant='outline' onClick={stopAndRefresh}>
            {t('Stop waiting and refresh')}
          </Button>
        )}
      </ConfirmDialog>
      <SecureVerificationDialog {...command.verification.dialogProps} />
    </>
  )
}
