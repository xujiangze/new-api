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
import { Link } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'

import { usePromotionAccess } from '../hooks/use-promotion-query'
import type { PromotionEventFilters, PromotionFilters } from '../types'
import { PromotionAdjustmentRecords } from './promotion-adjustment-records'
import { PromotionEventTable } from './promotion-event-table'
import { PromotionReconciliationTotals } from './promotion-reconciliation-totals'

export function PromotionReconciliation(props: {
  userId: number
  filters: PromotionFilters
  record?: string
  initialFilters?: Pick<
    PromotionEventFilters,
    'invitee_user_id' | 'rule_id' | 'kind' | 'source' | 'state'
  >
  onFiltersChange?: (
    filters: Omit<PromotionEventFilters, keyof PromotionFilters>
  ) => void
}) {
  const { t } = useTranslation()
  const access = usePromotionAccess()
  if (access.scope !== 'admin') {
    return <ErrorState title={t('Promotion Star access is unavailable')} />
  }
  return (
    <div className='space-y-6'>
      <PromotionReconciliationTotals
        userId={props.userId}
        filters={props.filters}
      />
      <section
        aria-label={t('Consumption and refund events')}
        className='space-y-3'
      >
        <div className='flex flex-wrap items-start justify-between gap-3'>
          <div className='space-y-2'>
            <h3 className='text-sm font-medium'>
              {t('Consumption and refund events')}
            </h3>
            <p className='text-muted-foreground text-sm'>
              {t(
                'Includes counted, not counted, pending review, processing and unsettled events. Dates use Asia/Shanghai; unsettled events use their creation time.'
              )}
            </p>
            <p className='text-muted-foreground text-sm'>
              {t(
                'Subscription allowance usage is not wallet consumption and does not appear here.'
              )}
            </p>
          </div>
          <Button
            variant='outline'
            render={
              <Link
                to='/promotion-star-admin'
                search={{ tab: 'review', review_user: props.userId }}
              />
            }
          >
            {t('View pending review')}
          </Button>
        </div>
        <PromotionEventTable
          userId={props.userId}
          filters={props.filters}
          record={props.record}
          initialFilters={props.initialFilters}
          onFiltersChange={props.onFiltersChange}
        />
      </section>
      <PromotionAdjustmentRecords
        userId={props.userId}
        filters={props.filters}
      />
    </div>
  )
}
