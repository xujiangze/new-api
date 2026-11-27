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
import type { ColumnDef } from '@tanstack/react-table'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { getPromotionAdjustments } from '../api'
import { usePromotionQuery } from '../hooks/use-promotion-query'
import { promotionTime } from '../lib/format'
import type { PromotionAdjustmentRecord, PromotionFilters } from '../types'
import { PromotionAmount } from './promotion-amount'
import { PromotionUserLabel } from './promotion-event-cells'
import { PromotionTable } from './promotion-table'

export function PromotionAdjustmentRecords(props: {
  userId: number
  filters: PromotionFilters
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [pagination, setPagination] = useState({ pageIndex: 0, pageSize: 20 })
  const params = {
    ...props.filters,
    p: pagination.pageIndex + 1,
    page_size: pagination.pageSize,
  }
  const query = usePromotionQuery(
    ['adjustment-records', props.userId, params],
    (signal) => getPromotionAdjustments(props.userId, params, signal)
  )
  const columns: ColumnDef<PromotionAdjustmentRecord>[] = [
    {
      accessorKey: 'occurred_at_ms',
      header: t('Date'),
      cell: ({ row }) => (
        <div className='space-y-1 whitespace-normal'>
          <p>{promotionTime(row.original.occurred_at_ms, locale)}</p>
          <p className='text-muted-foreground text-xs'>
            {t('Accounting date')}: {row.original.day}
          </p>
        </div>
      ),
      meta: { label: t('Date'), mobileTitle: true },
    },
    {
      accessorKey: 'id',
      header: t('ID'),
      cell: ({ row }) => formatNumber(row.original.id, locale),
      meta: { label: t('ID') },
    },
    {
      accessorKey: 'commission_quota',
      header: t('Commission adjustment'),
      cell: ({ row }) => (
        <PromotionAmount value={row.original.commission_quota} />
      ),
      meta: { label: t('Commission adjustment') },
    },
    {
      accessorKey: 'public_reason',
      header: t('Public reason'),
      cell: ({ row }) => (
        <p className='max-w-80 min-w-40 wrap-anywhere whitespace-pre-wrap'>
          {row.original.public_reason || '—'}
        </p>
      ),
      meta: { label: t('Public reason') },
    },
    {
      accessorKey: 'internal_evidence',
      header: t('Private evidence'),
      cell: ({ row }) => (
        <p className='max-w-80 min-w-40 wrap-anywhere whitespace-pre-wrap'>
          {row.original.internal_evidence || '—'}
        </p>
      ),
      meta: { label: t('Private evidence') },
    },
    {
      accessorKey: 'operator_id',
      header: t('Operator'),
      cell: ({ row }) => (
        <PromotionUserLabel
          userId={row.original.operator_id}
          username={row.original.operator_username}
          displayName={row.original.operator_display_name}
        />
      ),
      meta: { label: t('Operator') },
    },
  ]
  return (
    <section aria-label={t('Commission adjustments')} className='space-y-3'>
      <h3 className='text-sm font-medium'>{t('Commission adjustments')}</h3>
      <p className='text-muted-foreground text-sm'>
        {t(
          'Adjustments use only the selected dates. Invitee, kind, source, outcome and record filters do not apply.'
        )}
      </p>
      <PromotionTable
        columns={columns}
        page={query.data}
        pagination={pagination}
        onPaginationChange={setPagination}
        loading={query.isPending}
        fetching={query.isFetching}
        error={query.isError}
        onRetry={() => void query.refetch()}
        emptyTitle={t('No commission adjustments in this period')}
      />
    </section>
  )
}
