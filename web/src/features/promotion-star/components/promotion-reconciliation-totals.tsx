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
import { useQueryClient } from '@tanstack/react-query'
import { useCallback, useId, useMemo, useSyncExternalStore } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import { getPromotionReconciliation } from '../api'
import {
  usePromotionAccess,
  usePromotionQuery,
} from '../hooks/use-promotion-query'
import { promotionTime } from '../lib/format'
import type {
  PromotionFilters,
  PromotionReconciliation,
  PromotionReconciliationTotals as ReconciliationTotals,
} from '../types'
import { PromotionAmount } from './promotion-amount'

function ReconciliationComparison(props: {
  data: PromotionReconciliation
  checkedAt: number
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const mismatched = new Set(props.data.mismatched)
  const rows: Array<{ key: keyof ReconciliationTotals; label: string }> = [
    { key: 'wallet_consumption', label: t('Wallet consumption') },
    { key: 'wallet_refund', label: t('Wallet refunds') },
    { key: 'wallet_net', label: t('Net wallet consumption') },
    { key: 'commission_earned', label: t('Commission earned') },
    { key: 'commission_reversed', label: t('Commission reversals') },
    { key: 'commission', label: t('Net consumption commission') },
    { key: 'adjustment', label: t('Commission adjustments') },
    { key: 'commission_net', label: t('Net commission') },
  ]
  const states: Record<string, string> = {
    processed: t('Counted / reversed'),
    ignored: t('Not counted'),
    review: t('Pending review'),
    pending: t('Processing'),
    provisional: t('Awaiting settlement'),
  }
  let status = t('Totals match')
  if (!props.data.stable) status = t('Processing; recheck totals')
  else if (mismatched.size > 0) status = t('Totals differ')
  return (
    <div className='space-y-3'>
      <div role='status' className='space-y-2 text-sm'>
        <Badge
          variant={
            props.data.stable && mismatched.size > 0 ? 'destructive' : 'outline'
          }
        >
          {status}
        </Badge>
        {!props.data.stable && (
          <p className='text-muted-foreground'>
            {t(
              'Data changed while totals were being checked. Recheck after processing finishes; differences are not confirmed.'
            )}
          </p>
        )}
        <p className='text-muted-foreground'>
          {t('Last checked {{time}}', {
            time: promotionTime(props.checkedAt, locale),
          })}
        </p>
      </div>
      <StaticDataTable
        data={rows}
        getRowKey={(row) => row.key}
        tableProps={{ 'aria-label': t('Reconciliation totals') }}
        getRowClassName={(row) =>
          cn(
            props.data.stable &&
              mismatched.has(row.key) &&
              'text-destructive bg-destructive/5'
          )
        }
        columns={[
          { id: 'metric', header: t('Metric'), cell: (row) => row.label },
          {
            id: 'details',
            header: t('Detail totals'),
            cell: (row) => (
              <div className='flex flex-col gap-1'>
                <PromotionAmount value={props.data.details[row.key]} />
                <span className='text-muted-foreground font-mono text-xs break-all'>
                  {t('{{amount}} quota units (exact)', {
                    amount: props.data.details[row.key],
                  })}
                </span>
              </div>
            ),
          },
          {
            id: 'summary',
            header: t('Overview totals'),
            cell: (row) => (
              <div className='flex flex-col gap-1'>
                <PromotionAmount value={props.data.summary[row.key]} />
                <span className='text-muted-foreground font-mono text-xs break-all'>
                  {t('{{amount}} quota units (exact)', {
                    amount: props.data.summary[row.key],
                  })}
                </span>
              </div>
            ),
          },
          {
            id: 'comparison',
            header: t('Comparison'),
            cell: (row) => {
              if (!props.data.stable) return t('Comparison pending')
              return mismatched.has(row.key) ? t('Mismatch') : t('Match')
            },
          },
        ]}
      />
      <dl className='flex flex-wrap gap-x-5 gap-y-2 text-sm'>
        {Object.entries(states).map(([state, label]) => (
          <div key={state} className='flex gap-2'>
            <dt className='text-muted-foreground'>{label}</dt>
            <dd className='font-mono tabular-nums'>
              {formatNumber(props.data.counts[state] ?? 0, locale)}
            </dd>
          </div>
        ))}
      </dl>
      <p className='text-muted-foreground text-sm'>
        {t(
          'Only counted consumption, reversed refunds and commission adjustments enter the comparison. Other outcomes are shown as record counts only.'
        )}
      </p>
    </div>
  )
}

export function PromotionReconciliationTotals(props: {
  userId: number
  filters: PromotionFilters
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const access = usePromotionAccess()
  const checkScope = useId()
  const key = useMemo(
    () => ['reconciliation-totals', props.userId, props.filters, checkScope],
    [checkScope, props.filters, props.userId]
  )
  // Disabled observers do not refetch on focus or invalidation. A unique scope
  // also prevents a previous visit from appearing to be a new calculation.
  const query = usePromotionQuery(
    key,
    (signal) => getPromotionReconciliation(props.userId, props.filters, signal),
    false
  )
  const queryKey = useMemo(
    () => ['promotion-star', access.actorId, access.scope, ...key],
    [access.actorId, access.scope, key]
  )
  const subscribe = useCallback(
    (onChange: () => void) => client.getQueryCache().subscribe(onChange),
    [client]
  )
  const getInvalidated = useCallback(
    () => client.getQueryState(queryKey)?.isInvalidated ?? false,
    [client, queryKey]
  )
  // Promotion commands invalidate the actor's queries. Do not keep presenting
  // an old successful comparison after a review or adjustment was saved.
  const invalidated = useSyncExternalStore(
    subscribe,
    getInvalidated,
    getInvalidated
  )
  return (
    <Card>
      <CardHeader className='flex flex-wrap items-start justify-between gap-3'>
        <div className='space-y-2'>
          <CardTitle>{t('Reconciliation totals')}</CardTitle>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Compare server-calculated detail and overview totals for the selected dates. Event filters do not apply.'
            )}
          </p>
        </div>
        <Button
          type='button'
          variant='outline'
          disabled={query.isFetching}
          onClick={() => void query.refetch()}
        >
          {query.data ? t('Recheck totals') : t('Check totals')}
        </Button>
      </CardHeader>
      <CardContent aria-busy={query.isFetching}>
        {query.isFetching && <LoadingState message={t('Checking totals...')} />}
        {!query.isFetching && query.isError && (
          <ErrorState
            title={t('Failed to check totals')}
            onRetry={() => void query.refetch()}
          />
        )}
        {!query.isFetching &&
          !query.isError &&
          (!query.data || invalidated) && (
            <EmptyState
              title={
                invalidated
                  ? t('Data changed after the last check')
                  : t('Totals have not been checked')
              }
              description={t('Use Check totals to calculate a new comparison.')}
              className='min-h-40'
            />
          )}
        {!query.isFetching && !query.isError && query.data && !invalidated && (
          <ReconciliationComparison
            data={query.data}
            checkedAt={query.dataUpdatedAt}
          />
        )}
      </CardContent>
    </Card>
  )
}
