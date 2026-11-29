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
import type {
  ColumnDef,
  ColumnFiltersState,
  RowSelectionState,
} from '@tanstack/react-table'
import { useEffect, useId, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { DataTableBulkActions, TruncatedCell } from '@/components/data-table'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { SecureVerificationDialog } from '@/features/auth/secure-verification'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatNumber } from '@/lib/format'

import { getPromotionReviewEvents } from '../api'
import { usePromotionCommand } from '../hooks/use-promotion-command'
import { usePromotionQuery } from '../hooks/use-promotion-query'
import { initialPromotionDates, promotionTime } from '../lib/format'
import type {
  PromotionReviewBatchAction,
  PromotionReviewBatchSelection,
  PromotionReviewEvent,
  PromotionReviewFilters,
} from '../types'
import { PromotionAmount } from './promotion-amount'
import { PromotionDates } from './promotion-dates'
import { PromotionReviewBatchDialog } from './promotion-review-batch-dialog'
import { PromotionTable } from './promotion-table'

const reviewSchema = z.object({
  reason: z
    .string()
    .trim()
    .min(1, 'A public reason is required')
    .max(500, 'Use at most 500 characters'),
})

function ReviewDialog(props: {
  event: PromotionReviewEvent
  state: 'pending' | 'ignored'
  onClose: () => void
}) {
  const { t } = useTranslation()
  const command = usePromotionCommand()
  const form = useForm<z.infer<typeof reviewSchema>>({
    resolver: zodResolver(reviewSchema),
    defaultValues: { reason: '' },
  })
  const title =
    props.state === 'pending'
      ? t('Confirm reconciliation')
      : t('Exclude from commission')
  return (
    <>
      <ConfirmDialog
        open={!command.verification.isActive}
        onOpenChange={(open) => {
          if (!open && !command.busy) props.onClose()
        }}
        title={title}
        desc={t(
          'This preserves the original amount and settlement time. Unknown settlement outcomes can only be excluded; use a separate commission adjustment if needed.'
        )}
        isLoading={command.busy}
        destructive={props.state === 'ignored'}
        confirmText={t('Verify and save')}
        handleConfirm={() =>
          void form.handleSubmit(async (values) => {
            const saved = await command.submit({
              action: 'review',
              user_id: props.event.user_id,
              event_id: props.event.id,
              event_key: props.event.event_key,
              payload: {
                state: props.state,
                reason: values.reason,
                expected_updated_at_ms: props.event.updated_at_ms,
                expected_quota: props.event.quota,
                expected_settled_at_ms: props.event.settled_at_ms,
              },
            })
            if (saved) props.onClose()
          })()
        }
      >
        <p className='text-sm'>
          {t('User ID')}: {props.event.user_id} ·{' '}
          <PromotionAmount value={props.event.quota} />
        </p>
        <Form {...form}>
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
                    readOnly={command.busy}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
        </Form>
      </ConfirmDialog>
      <SecureVerificationDialog {...command.verification.dialogProps} />
    </>
  )
}

export function PromotionReview(props: {
  userId?: number
  filters?: PromotionReviewFilters
  onFiltersChange?: (filters: PromotionReviewFilters) => void
  batchId?: number
  onBatchIdChange?: (batchId: number | undefined) => void
}) {
  const [localFilters, setLocalFilters] = useState<PromotionReviewFilters>({})
  const filters = props.filters ?? localFilters
  const applied =
    props.userId === undefined ? filters : { ...filters, user_id: props.userId }
  return (
    <PromotionReviewList
      key={JSON.stringify([
        applied.user_id,
        applied.invitee_user_id,
        applied.start_date,
        applied.end_date,
        applied.kind,
        applied.source,
        applied.reason,
        applied.state,
      ])}
      filters={applied}
      onFiltersChange={props.onFiltersChange ?? setLocalFilters}
      batchId={props.batchId}
      onBatchIdChange={props.onBatchIdChange}
    />
  )
}

function PromotionReviewList(props: {
  filters: PromotionReviewFilters
  onFiltersChange: (filters: PromotionReviewFilters) => void
  batchId?: number
  onBatchIdChange?: (batchId: number | undefined) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const formId = useId()
  const [pagination, setPagination] = useState({ pageIndex: 0, pageSize: 20 })
  const [review, setReview] = useState<{
    event: PromotionReviewEvent
    state: 'pending' | 'ignored'
  } | null>(null)
  const [batch, setBatch] = useState<{
    selection: PromotionReviewBatchSelection
    count: number
    action: PromotionReviewBatchAction
  } | null>(null)
  const [rowSelection, setRowSelection] = useState<RowSelectionState>({})
  const [localBatchId, setLocalBatchId] = useState<number | undefined>(
    props.batchId
  )
  const existingBatchId = props.onBatchIdChange ? props.batchId : localBatchId
  useEffect(() => {
    if (existingBatchId !== undefined) setBatch(null)
  }, [existingBatchId])
  const batchIdForm = useForm<{ batch_id: string }>({
    resolver: zodResolver(
      z.object({
        batch_id: z
          .string()
          .trim()
          .refine(
            (value) =>
              /^\d+$/.test(value) &&
              Number.isSafeInteger(Number(value)) &&
              Number(value) > 0,
            'Enter a valid positive batch ID'
          ),
      })
    ),
    defaultValues: { batch_id: '' },
  })
  const changeBatchId = (batchId: number | undefined) => {
    if (props.onBatchIdChange) {
      props.onBatchIdChange(batchId)
      return
    }
    setLocalBatchId(batchId)
  }
  const [allFiltered, setAllFiltered] = useState(false)
  const [promoter, setPromoter] = useState(
    props.filters.user_id?.toString() ?? ''
  )
  const [invitee, setInvitee] = useState(
    props.filters.invitee_user_id?.toString() ?? ''
  )
  const [dateLimited, setDateLimited] = useState(
    !!(props.filters.start_date || props.filters.end_date)
  )
  const [dates, setDates] = useState(() => ({
    ...initialPromotionDates(),
    ...(props.filters.start_date && { start_date: props.filters.start_date }),
    ...(props.filters.end_date && { end_date: props.filters.end_date }),
  }))
  const [invalid, setInvalid] = useState<
    'promoter' | 'invitee' | 'date_order' | 'date_range' | null
  >(null)
  const [columnFilters, setColumnFilters] = useState<ColumnFiltersState>(() =>
    (['kind', 'source', 'reason', 'state'] as const)
      .filter((key) => props.filters[key] !== undefined)
      .map((id) => ({ id, value: [props.filters[id]] }))
  )
  const params = {
    ...props.filters,
    p: pagination.pageIndex + 1,
    page_size: pagination.pageSize,
  }
  const start = props.filters.start_date
  const end = props.filters.end_date
  const invalidAppliedDates =
    Boolean(start) !== Boolean(end) ||
    (!!start &&
      !!end &&
      (start > end || dayjs(end).diff(dayjs(start), 'day') >= 366))
  const query = usePromotionQuery(
    ['review-events', params],
    (signal) => getPromotionReviewEvents(params, signal),
    !invalidAppliedDates
  )
  const total = query.data?.total ?? 0
  const selectedIds = (query.data?.items ?? [])
    .filter(
      (event) =>
        rowSelection[String(event.id)] &&
        (event.state === 'review' || event.state === 'provisional')
    )
    .map((event) => event.id)
  const clearSelection = () => {
    setRowSelection({})
    setAllFiltered(false)
  }
  const openBatch = (action: PromotionReviewBatchAction) => {
    if (query.isFetching || query.isError || invalidAppliedDates) return
    const count = allFiltered ? total : selectedIds.length
    if (count < 1 || count > 1000) return
    setBatch({
      selection: allFiltered
        ? { selection: 'filter', filters: { ...props.filters } }
        : { selection: 'ids', event_ids: [...selectedIds] },
      count,
      action,
    })
  }
  const states: Record<string, string> = {
    review: t('Pending review'),
    pending: t('Processing'),
    processed: t('Processed'),
    ignored: t('Excluded'),
    provisional: t('Awaiting settlement'),
  }
  const sources: Record<string, string> = {
    wallet_usage: t('Wallet consumption'),
    subscription_balance: t('Subscription balance'),
    manual_adjustment: t('Commission adjustments'),
  }
  const kinds: Record<string, string> = {
    consumption: t('Consumption'),
    refund: t('Refund'),
  }
  const reasonLabels = {
    batch_update: t('Batch wallet update requires review'),
    settlement_unconfirmed: t('Settlement unconfirmed'),
    reservation_unconfirmed: t('Wallet reservation unconfirmed'),
    realtime: t('Realtime wallet debit'),
    original_in_review: t('Original event requires review'),
    unknown: t('Other review reason'),
  }
  const columns: ColumnDef<PromotionReviewEvent>[] = [
    {
      id: 'select',
      header: ({ table }) => (
        <Checkbox
          checked={allFiltered || table.getIsAllPageRowsSelected()}
          indeterminate={table.getIsSomePageRowsSelected()}
          disabled={query.isFetching || allFiltered}
          onCheckedChange={(checked) =>
            table.toggleAllPageRowsSelected(checked)
          }
          aria-label={t('Select this page')}
        />
      ),
      cell: ({ row }) => (
        <Checkbox
          checked={allFiltered || row.getIsSelected()}
          disabled={query.isFetching || allFiltered || !row.getCanSelect()}
          onCheckedChange={(checked) => row.toggleSelected(checked)}
          aria-label={t('Select event {{id}}', { id: row.original.id })}
        />
      ),
      enableHiding: false,
      enableSorting: false,
      size: 40,
    },
    {
      accessorKey: 'user_id',
      header: t('User ID'),
      cell: ({ row }) => formatNumber(row.original.user_id, locale),
      meta: { label: t('User ID'), mobileTitle: true },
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
      cell: ({ row }) => kinds[row.original.kind ?? ''] ?? t('Unknown'),
      meta: { label: t('Kind') },
    },
    {
      accessorKey: 'source',
      header: t('Source'),
      cell: ({ row }) => sources[row.original.source] ?? t('Unknown'),
      meta: { label: t('Source') },
    },
    {
      accessorKey: 'state',
      header: t('Status'),
      cell: ({ row }) => states[row.original.state] ?? t('Unknown'),
      meta: { label: t('Status') },
    },
    {
      accessorKey: 'quota',
      header: t('Amount'),
      cell: ({ row }) => <PromotionAmount value={row.original.quota} />,
      meta: { label: t('Amount') },
    },
    {
      accessorKey: 'settled_at_ms',
      header: t('Settlement time'),
      cell: ({ row }) => promotionTime(row.original.settled_at_ms, locale),
      meta: { label: t('Settlement time') },
    },
    {
      id: 'reason',
      accessorKey: 'review_reason',
      header: t('Review reason'),
      cell: ({ row }) => {
        const reason = row.original.review_reason
        let label = reason || '—'
        if (reason === 'Funding requires reconciliation') {
          label = t('Funding requires reconciliation')
        }
        if (reason === 'Realtime wallet debits require reconciliation') {
          label = t('Realtime wallet debits require reconciliation')
        }
        if (reason === 'Wallet reservation requires reconciliation') {
          label = t('Wallet reservation requires reconciliation')
        }
        return <TruncatedCell className='max-w-64'>{label}</TruncatedCell>
      },
      meta: { label: t('Review reason') },
    },
    {
      id: 'actions',
      header: t('Actions'),
      cell: ({ row }) =>
        row.original.state === 'review' && (
          <div className='flex flex-wrap gap-2'>
            <Button
              variant='outline'
              size='sm'
              disabled={row.original.can_confirm !== true || query.isFetching}
              onClick={() =>
                setReview({ event: row.original, state: 'pending' })
              }
            >
              {t('Confirm reconciliation')}
            </Button>
            <Button
              variant='outline'
              size='sm'
              disabled={query.isFetching}
              onClick={() =>
                setReview({ event: row.original, state: 'ignored' })
              }
            >
              {t('Exclude from commission')}
            </Button>
          </div>
        ),
      meta: { label: t('Actions') },
    },
  ]
  return (
    <div className='space-y-3'>
      <p className='text-muted-foreground text-sm'>
        {t(
          'Unknown settlement outcomes cannot be confirmed. Exclude them and append a separate adjustment after investigation.'
        )}
      </p>
      <Form {...batchIdForm}>
        <form
          className='flex flex-wrap items-end gap-2'
          onSubmit={batchIdForm.handleSubmit((values) => {
            clearSelection()
            setBatch(null)
            changeBatchId(Number(values.batch_id))
          })}
        >
          <FormField
            control={batchIdForm.control}
            name='batch_id'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Review batch ID')}</FormLabel>
                <FormControl>
                  <Input
                    {...field}
                    inputMode='numeric'
                    className='w-full sm:w-48'
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <Button type='submit' variant='outline'>
            {t('Open review batch')}
          </Button>
        </form>
      </Form>
      {invalidAppliedDates && (
        <Alert variant='destructive'>
          <AlertDescription>
            {t(
              'Apply both dates in order with a range of at most 366 days, or reset the date filter.'
            )}
          </AlertDescription>
        </Alert>
      )}
      <div className='flex flex-wrap items-center gap-2 text-sm'>
        <p>{t('Batch selection uses the last applied search filters.')}</p>
        <Button
          variant='outline'
          size='sm'
          disabled={
            query.isFetching || query.isError || total < 1 || total > 1000
          }
          onClick={() => {
            setRowSelection({})
            setAllFiltered(true)
          }}
        >
          {t('Select all filtered records')}
        </Button>
        <span className='text-muted-foreground'>
          {t('Filtered records: {{total}}', {
            total: formatNumber(total, locale),
          })}
        </span>
      </div>
      {total > 1000 && (
        <p role='alert' className='text-muted-foreground text-sm'>
          {t(
            'A batch can contain at most 1,000 records. Narrow the filters before previewing.'
          )}
        </p>
      )}
      {allFiltered && (
        <Alert>
          <AlertDescription className='flex flex-wrap items-center gap-2'>
            <span>
              {t('All filtered records: {{total}}', {
                total: formatNumber(total, locale),
              })}
            </span>
            <Button
              variant='outline'
              size='sm'
              disabled={query.isFetching}
              onClick={() => openBatch('confirm')}
            >
              {t('Preview bulk confirmation')}
            </Button>
            <Button
              variant='outline'
              size='sm'
              disabled={query.isFetching}
              onClick={() => openBatch('exclude')}
            >
              {t('Preview bulk exclusion')}
            </Button>
            <Button variant='ghost' size='sm' onClick={clearSelection}>
              {t('Clear selection')}
            </Button>
          </AlertDescription>
        </Alert>
      )}
      <PromotionTable
        columns={columns}
        page={query.data}
        pagination={pagination}
        onPaginationChange={(updater) => {
          clearSelection()
          setPagination(updater)
        }}
        loading={query.isPending && !invalidAppliedDates}
        fetching={query.isFetching}
        error={query.isError}
        onRetry={() => void query.refetch()}
        getRowId={(event) => String(event.id)}
        enableRowSelection={(row) =>
          !query.isFetching &&
          !allFiltered &&
          !invalidAppliedDates &&
          (row.original.state === 'review' ||
            row.original.state === 'provisional')
        }
        rowSelection={rowSelection}
        onRowSelectionChange={setRowSelection}
        showMobileBulkActions
        mobileProps={{
          enableRowSelection:
            !allFiltered && !query.isFetching && !invalidAppliedDates,
        }}
        renderBulkActions={(table) => (
          <DataTableBulkActions
            table={table}
            entityName={t('Records')}
            placement='inline'
          >
            <Button
              variant='outline'
              size='sm'
              disabled={query.isFetching}
              onClick={() => openBatch('confirm')}
            >
              {t('Preview bulk confirmation')}
            </Button>
            <Button
              variant='outline'
              size='sm'
              disabled={query.isFetching}
              onClick={() => openBatch('exclude')}
            >
              {t('Preview bulk exclusion')}
            </Button>
          </DataTableBulkActions>
        )}
        columnFilters={columnFilters}
        onColumnFiltersChange={(updater) => {
          clearSelection()
          setColumnFilters(updater)
        }}
        toolbarProps={{
          customSearch: (
            <>
              <Input
                aria-label={t('Promoter user ID')}
                placeholder={t('Promoter user ID')}
                inputMode='numeric'
                value={promoter}
                onChange={(event) => {
                  clearSelection()
                  setPromoter(event.target.value)
                }}
                aria-invalid={invalid === 'promoter'}
                aria-describedby={
                  invalid === 'promoter' ? `${formId}-error` : undefined
                }
                className='w-full sm:w-40'
              />
              <Input
                aria-label={t('Invitee user ID')}
                placeholder={t('Invitee user ID')}
                inputMode='numeric'
                value={invitee}
                onChange={(event) => {
                  clearSelection()
                  setInvitee(event.target.value)
                }}
                aria-invalid={invalid === 'invitee'}
                aria-describedby={
                  invalid === 'invitee' ? `${formId}-error` : undefined
                }
                className='w-full sm:w-40'
              />
              <div className='flex items-center gap-2'>
                <Checkbox
                  id={`${formId}-dates`}
                  checked={dateLimited}
                  onCheckedChange={(checked) => {
                    clearSelection()
                    setDateLimited(checked)
                  }}
                />
                <Label htmlFor={`${formId}-dates`}>
                  {t('Limit by date range')}
                </Label>
              </div>
              {dateLimited && (
                <PromotionDates
                  value={dates}
                  onChange={(next) => {
                    clearSelection()
                    setDates(next)
                  }}
                />
              )}
            </>
          ),
          filters: [
            {
              columnId: 'kind',
              title: t('Kind'),
              options: Object.entries(kinds).map(([value, label]) => ({
                value,
                label,
              })),
              singleSelect: true,
            },
            {
              columnId: 'source',
              title: t('Source'),
              options: [
                { value: 'wallet_usage', label: t('Wallet consumption') },
                {
                  value: 'subscription_balance',
                  label: t('Subscription balance'),
                },
              ],
              singleSelect: true,
            },
            {
              columnId: 'state',
              title: t('Status'),
              options: [
                { value: 'review', label: t('Pending review') },
                { value: 'provisional', label: t('Awaiting settlement') },
              ],
              singleSelect: true,
            },
            {
              columnId: 'reason',
              title: t('Review reason'),
              options: Object.entries(reasonLabels).map(([value, label]) => ({
                value,
                label,
              })),
              singleSelect: true,
            },
          ],
          hideViewOptions: true,
          collapsibleOnMobile: true,
          hasAdditionalFilters:
            !!promoter ||
            !!invitee ||
            dateLimited ||
            Object.values(props.filters).some((value) => value !== undefined),
          onReset: () => {
            clearSelection()
            setPromoter('')
            setInvitee('')
            setDateLimited(false)
            setDates(initialPromotionDates())
            setColumnFilters([])
            setInvalid(null)
            setPagination((previous) => ({ ...previous, pageIndex: 0 }))
            props.onFiltersChange({})
            if (
              Object.values(props.filters).every(
                (value) => value === undefined
              ) &&
              pagination.pageIndex === 0
            ) {
              void query.refetch()
            }
          },
          onSearch: () => {
            const promoterText = promoter.trim()
            const inviteeText = invitee.trim()
            const userId = Number(promoterText)
            const inviteeId = Number(inviteeText)
            if (
              promoterText &&
              (!/^\d+$/.test(promoterText) ||
                !Number.isSafeInteger(userId) ||
                userId <= 0)
            ) {
              setInvalid('promoter')
              return
            }
            if (
              inviteeText &&
              (!/^\d+$/.test(inviteeText) ||
                !Number.isSafeInteger(inviteeId) ||
                inviteeId <= 0)
            ) {
              setInvalid('invitee')
              return
            }
            if (dateLimited && dates.start_date > dates.end_date) {
              setInvalid('date_order')
              return
            }
            if (
              dateLimited &&
              dayjs(dates.end_date).diff(dayjs(dates.start_date), 'day') >= 366
            ) {
              setInvalid('date_range')
              return
            }
            const enumFilters = z
              .object({
                kind: z.enum(['consumption', 'refund']).optional(),
                source: z
                  .enum(['wallet_usage', 'subscription_balance'])
                  .optional(),
                state: z.enum(['review', 'provisional']).optional(),
                reason: z
                  .enum([
                    'batch_update',
                    'settlement_unconfirmed',
                    'reservation_unconfirmed',
                    'realtime',
                    'original_in_review',
                    'unknown',
                  ])
                  .optional(),
              })
              .parse(
                Object.fromEntries(
                  columnFilters.map((filter) => [
                    filter.id,
                    Array.isArray(filter.value) ? filter.value[0] : undefined,
                  ])
                )
              )
            const next: PromotionReviewFilters = {
              ...(promoterText && { user_id: userId }),
              ...(inviteeText && { invitee_user_id: inviteeId }),
              ...(dateLimited && dates),
              ...enumFilters,
            }
            const unchanged = (
              [
                'user_id',
                'invitee_user_id',
                'start_date',
                'end_date',
                'kind',
                'source',
                'state',
                'reason',
              ] as const
            ).every((key) => next[key] === props.filters[key])
            clearSelection()
            setInvalid(null)
            props.onFiltersChange(next)
            setPagination((previous) => ({ ...previous, pageIndex: 0 }))
            if (unchanged && pagination.pageIndex === 0) void query.refetch()
          },
          searchLoading: query.isFetching,
        }}
      />
      {invalid && (
        <p
          id={`${formId}-error`}
          role='alert'
          className='text-destructive text-sm'
        >
          {(invalid === 'promoter' || invalid === 'invitee') &&
            t('Enter a valid positive user ID')}
          {invalid === 'date_order' &&
            t('End date must not be before start date')}
          {invalid === 'date_range' &&
            t('Select a date range of at most 366 days')}
        </p>
      )}
      {review && (
        <ReviewDialog
          key={`${review.event.id}:${review.state}`}
          {...review}
          onClose={() => {
            setReview(null)
            clearSelection()
          }}
        />
      )}
      {batch && existingBatchId === undefined && (
        <PromotionReviewBatchDialog
          {...batch}
          onBatchCreated={(batchId) => {
            setBatch(null)
            changeBatchId(batchId)
          }}
          onClose={() => {
            setBatch(null)
            changeBatchId(undefined)
            clearSelection()
          }}
        />
      )}
      {existingBatchId !== undefined && (
        <PromotionReviewBatchDialog
          key={existingBatchId}
          batchId={existingBatchId}
          onClose={() => {
            changeBatchId(undefined)
            clearSelection()
          }}
        />
      )}
    </div>
  )
}
