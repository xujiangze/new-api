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
import type { ColumnDef, ColumnFiltersState } from '@tanstack/react-table'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Input } from '@/components/ui/input'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { getPromotionReconciliationEvents } from '../api'
import { usePromotionQuery } from '../hooks/use-promotion-query'
import { promotionTime } from '../lib/format'
import type {
  PromotionEventFilters,
  PromotionFilters,
  PromotionReconciliationEvent,
} from '../types'
import { PromotionAmount } from './promotion-amount'
import {
  PromotionEventOutcome,
  PromotionRecordLink,
  PromotionUserLabel,
} from './promotion-event-cells'
import { PromotionTable } from './promotion-table'

type EventFilters = Pick<
  PromotionEventFilters,
  'invitee_user_id' | 'rule_id' | 'kind' | 'source' | 'state' | 'record'
>

export function PromotionEventTable(props: {
  userId: number
  filters: PromotionFilters
  record?: string
  initialFilters?: Omit<EventFilters, 'record'>
  onFiltersChange?: (filters: EventFilters) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const errorId = useId()
  const [pagination, setPagination] = useState({ pageIndex: 0, pageSize: 20 })
  const [invitee, setInvitee] = useState(
    props.initialFilters?.invitee_user_id?.toString() ?? ''
  )
  const [record, setRecord] = useState(props.record ?? '')
  const [columnFilters, setColumnFilters] = useState<ColumnFiltersState>(() =>
    Object.entries(props.initialFilters ?? {})
      .filter(
        ([key, value]) =>
          key !== 'invitee_user_id' && key !== 'rule_id' && !!value
      )
      .map(([id, value]) => ({ id, value: [value] }))
  )
  const [applied, setApplied] = useState<EventFilters>(() => ({
    ...props.initialFilters,
    record: props.record?.trim() || undefined,
  }))
  const [invalid, setInvalid] = useState<'invitee' | 'record' | null>(null)
  const params = {
    ...props.filters,
    ...(props.onFiltersChange
      ? { ...props.initialFilters, record: props.record }
      : applied),
    p: pagination.pageIndex + 1,
    page_size: pagination.pageSize,
  }
  const query = usePromotionQuery(
    ['reconciliation-events', props.userId, params],
    (signal) => getPromotionReconciliationEvents(props.userId, params, signal)
  )
  const kinds: Record<string, string> = {
    consumption: t('Consumption'),
    refund: t('Refund'),
  }
  const sources: Record<string, string> = {
    wallet_usage: t('Wallet consumption'),
    subscription_balance: t('Subscription balance'),
  }
  const columns: ColumnDef<PromotionReconciliationEvent>[] = [
    {
      accessorKey: 'settled_at_ms',
      header: t('Date'),
      cell: ({ row }) => (
        <div className='space-y-1 whitespace-normal'>
          <p>
            {promotionTime(
              row.original.settled_at_ms || row.original.created_at_ms,
              locale
            )}
          </p>
          <p className='text-muted-foreground text-xs'>
            {row.original.settled_at_ms > 0
              ? t('Settlement time')
              : t('Creation time')}
            {' · '}
            {t('Event {{id}}', { id: formatNumber(row.original.id, locale) })}
          </p>
        </div>
      ),
      meta: { label: t('Date'), mobileTitle: true },
    },
    {
      accessorKey: 'invitee_user_id',
      header: t('Invitee'),
      cell: ({ row }) => (
        <PromotionUserLabel
          userId={row.original.invitee_user_id}
          username={row.original.invitee_username}
          displayName={row.original.invitee_display_name}
        />
      ),
      meta: { label: t('Invitee') },
    },
    {
      accessorKey: 'kind',
      header: t('Kind'),
      cell: ({ row }) => kinds[row.original.kind] ?? t('Unknown'),
      meta: { label: t('Kind') },
    },
    {
      accessorKey: 'source',
      header: t('Source'),
      cell: ({ row }) => sources[row.original.source] ?? t('Unknown'),
      meta: { label: t('Source') },
    },
    {
      accessorKey: 'quota',
      header: t('Amount'),
      cell: ({ row }) => <PromotionAmount value={row.original.quota} />,
      meta: { label: t('Amount') },
    },
    {
      accessorKey: 'rule_id',
      header: t('Rule / rate'),
      cell: ({ row }) => {
        if (row.original.rule_id <= 0) return '—'
        return (
          <div className='space-y-1 font-mono tabular-nums'>
            <p>{formatNumber(row.original.rule_id, locale)}</p>
            <p className='text-muted-foreground text-xs'>
              {formatNumber(row.original.rate_bps / 100, locale)}%
            </p>
          </div>
        )
      },
      meta: { label: t('Rule / rate') },
    },
    {
      accessorKey: 'commission_quota',
      header: t('Commission'),
      cell: ({ row }) =>
        row.original.state === 'processed' ? (
          <PromotionAmount value={row.original.commission_quota} />
        ) : (
          '—'
        ),
      meta: { label: t('Commission') },
    },
    {
      accessorKey: 'state',
      header: t('Outcome'),
      cell: ({ row }) => <PromotionEventOutcome event={row.original} />,
      meta: { label: t('Outcome') },
    },
    {
      accessorKey: 'record_id',
      header: t('Source record'),
      cell: ({ row }) => <PromotionRecordLink event={row.original} />,
      meta: { label: t('Source record') },
    },
  ]
  return (
    <div className='space-y-3'>
      {props.initialFilters?.rule_id !== undefined && (
        <p className='text-muted-foreground text-sm'>
          {t('Rule')}: {formatNumber(props.initialFilters.rule_id, locale)}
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
        columnFilters={columnFilters}
        onColumnFiltersChange={setColumnFilters}
        emptyTitle={t('No consumption or refund events')}
        emptyDescription={t(
          'Try another date range or clear the event filters.'
        )}
        toolbarProps={{
          customSearch: (
            <>
              <Input
                aria-label={t('Invitee user ID')}
                placeholder={t('Invitee user ID')}
                inputMode='numeric'
                value={invitee}
                onChange={(event) => setInvitee(event.target.value)}
                aria-invalid={invalid === 'invitee'}
                aria-describedby={invalid === 'invitee' ? errorId : undefined}
                className='w-full sm:w-40'
              />
              <Input
                aria-label={t('Record ID')}
                placeholder={t('Record ID')}
                value={record}
                maxLength={128}
                onChange={(event) => setRecord(event.target.value)}
                aria-invalid={invalid === 'record'}
                aria-describedby={invalid === 'record' ? errorId : undefined}
                className='w-full sm:w-60'
              />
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
              options: Object.entries(sources).map(([value, label]) => ({
                value,
                label,
              })),
              singleSelect: true,
            },
            {
              columnId: 'state',
              title: t('Outcome'),
              options: [
                { value: 'processed', label: t('Counted / reversed') },
                { value: 'ignored', label: t('Not counted') },
                { value: 'review', label: t('Pending review') },
                { value: 'pending', label: t('Processing') },
                { value: 'provisional', label: t('Awaiting settlement') },
              ],
              singleSelect: true,
            },
          ],
          hideViewOptions: true,
          collapsibleOnMobile: true,
          hasAdditionalFilters:
            !!invitee ||
            !!record ||
            props.initialFilters?.rule_id !== undefined ||
            Object.values(applied).some(Boolean),
          onReset: () => {
            setInvitee('')
            setRecord('')
            setColumnFilters([])
            setApplied({})
            props.onFiltersChange?.({})
            setInvalid(null)
            setPagination((previous) => ({ ...previous, pageIndex: 0 }))
          },
          onSearch: () => {
            const inviteeText = invitee.trim()
            const inviteeId = Number(inviteeText)
            if (
              inviteeText &&
              (!/^\d+$/.test(inviteeText) ||
                !Number.isSafeInteger(inviteeId) ||
                inviteeId <= 0)
            ) {
              setInvalid('invitee')
              return
            }
            const recordId = record.trim()
            if (
              recordId.length > 128 ||
              /\s/.test(recordId) ||
              [...recordId].some(
                (char) => char.charCodeAt(0) <= 31 || char.charCodeAt(0) === 127
              )
            ) {
              setInvalid('record')
              return
            }
            const next: EventFilters = {
              rule_id: props.initialFilters?.rule_id,
              invitee_user_id: inviteeText ? inviteeId : undefined,
              record: recordId || undefined,
            }
            for (const field of ['kind', 'source', 'state'] as const) {
              const value: unknown = columnFilters.find(
                (filter) => filter.id === field
              )?.value
              if (Array.isArray(value) && typeof value[0] === 'string') {
                next[field] = value[0]
              }
            }
            const current = props.onFiltersChange
              ? { ...props.initialFilters, record: props.record }
              : applied
            const unchanged = (
              [
                'invitee_user_id',
                'rule_id',
                'kind',
                'source',
                'state',
                'record',
              ] as const
            ).every((field) => current[field] === next[field])
            setInvalid(null)
            if (unchanged && pagination.pageIndex === 0) {
              void query.refetch()
              return
            }
            setApplied(next)
            props.onFiltersChange?.(next)
            setPagination((previous) => ({ ...previous, pageIndex: 0 }))
          },
          searchLoading: query.isFetching,
        }}
      />
      {invalid && (
        <p id={errorId} role='alert' className='text-destructive text-sm'>
          {invalid === 'invitee'
            ? t('Enter a valid positive user ID')
            : t('Use a record ID of at most 128 characters without whitespace')}
        </p>
      )}
    </div>
  )
}
