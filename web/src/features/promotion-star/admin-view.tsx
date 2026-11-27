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
import { Eye } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout/components/section-page-layout'
import { LoadingState } from '@/components/loading-state'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import dayjs from '@/lib/dayjs'

import { getPromotionProfile } from './api'
import { PromotionAccess } from './components/promotion-access'
import { PromotionDates } from './components/promotion-dates'
import { PromotionReconciliation } from './components/promotion-reconciliation'
import {
  PromotionInvitees,
  PromotionLedger,
} from './components/promotion-records'
import { PromotionRules } from './components/promotion-rules'
import { PromotionSummary } from './components/promotion-summary'
import { usePromotionQuery } from './hooks/use-promotion-query'
import {
  promotionAdminViewSearch,
  type PromotionAdminViewSearch,
} from './lib/admin-view'
import { initialPromotionDates } from './lib/format'

interface PromotionStarViewProps {
  userId: number
  search: PromotionAdminViewSearch
  onSearchChange: (search: PromotionAdminViewSearch) => void
}

function PromotionStarViewContent(props: PromotionStarViewProps) {
  const { t } = useTranslation()
  const [defaults] = useState(initialPromotionDates)
  const dates = {
    start_date: props.search.start_date ?? defaults.start_date,
    end_date: props.search.end_date ?? defaults.end_date,
  }
  const query = usePromotionQuery(['profile', props.userId], (signal) =>
    getPromotionProfile(props.userId, signal)
  )
  const tab = props.search.tab ?? 'overview'
  const invalidRange = dates.start_date > dates.end_date
  const excessiveRange =
    dayjs(dates.end_date).diff(dayjs(dates.start_date), 'day') >= 366
  const detailsKey = JSON.stringify([props.userId, dates, props.search])

  if (query.isError) {
    return (
      <ErrorState
        title={t('Promotion Star view is unavailable')}
        description={t('This user may not have a Promotion Star profile.')}
        onRetry={() => void query.refetch()}
      />
    )
  }
  if (!query.data) return <LoadingState />
  const profile = query.data
  const name = profile.user_deleted
    ? t('Deleted user #{{id}}', { id: profile.user_id })
    : `${profile.display_name || profile.username} (@${profile.username})`

  return (
    <div className='flex flex-col gap-4'>
      <Alert className='bg-background sticky top-0 z-10 shadow-sm'>
        <Eye aria-hidden='true' />
        <AlertTitle className='flex flex-wrap items-center gap-2'>
          <span className='break-all'>
            {t('Viewing Promotion Star {{name}} (#{{id}})', {
              name,
              id: profile.user_id,
            })}
          </span>
          <Badge variant='secondary'>{t('Read only')}</Badge>
          <Badge variant='outline'>
            {profile.status === 'active' ? t('Active') : t('Suspended')}
          </Badge>
        </AlertTitle>
        <AlertDescription>
          {t(
            'You are using your administrator account. The Promotion Star account is not signed in.'
          )}
          {profile.status === 'suspended' && (
            <p>
              {t(
                'Suspended: this user cannot currently access their Promotion Star pages.'
              )}
            </p>
          )}
        </AlertDescription>
      </Alert>
      <Tabs
        value={tab}
        onValueChange={(value) =>
          props.onSearchChange({
            tab: value as PromotionAdminViewSearch['tab'],
            ...dates,
          })
        }
        className='gap-4'
      >
        <div className='max-w-full overflow-x-auto pb-1'>
          <TabsList aria-label={t('Promotion Star view')}>
            <TabsTrigger value='overview'>{t('Overview')}</TabsTrigger>
            <TabsTrigger value='invitees'>{t('Direct invitees')}</TabsTrigger>
            <TabsTrigger value='ledger'>{t('Commission ledger')}</TabsTrigger>
            <TabsTrigger value='events'>
              {t('Reconciliation details')}
            </TabsTrigger>
            <TabsTrigger value='rules'>{t('Rule history')}</TabsTrigger>
          </TabsList>
        </div>
        {tab !== 'rules' && (
          <PromotionDates
            value={dates}
            onChange={(value) =>
              props.onSearchChange({ ...props.search, ...value })
            }
          />
        )}
        {tab !== 'rules' && (invalidRange || excessiveRange) ? (
          <Alert variant='destructive'>
            <AlertDescription>
              {invalidRange
                ? t('End time must be after start time')
                : t('Select a date range of at most 366 days')}
            </AlertDescription>
          </Alert>
        ) : (
          <>
            <TabsContent value='overview'>
              <PromotionSummary filters={dates} targetId={props.userId} />
            </TabsContent>
            <TabsContent value='invitees'>
              <PromotionInvitees
                key={detailsKey}
                filters={dates}
                targetId={props.userId}
              />
            </TabsContent>
            <TabsContent value='ledger'>
              <PromotionLedger
                key={detailsKey}
                filters={dates}
                targetId={props.userId}
              />
            </TabsContent>
            <TabsContent value='events'>
              <PromotionReconciliation
                key={detailsKey}
                userId={props.userId}
                filters={dates}
                record={props.search.record}
                onFiltersChange={(filters) =>
                  props.onSearchChange(
                    promotionAdminViewSearch.parse({
                      tab: 'events',
                      ...dates,
                      ...filters,
                    })
                  )
                }
                initialFilters={{
                  invitee_user_id: props.search.invitee_user_id,
                  rule_id: props.search.rule_id,
                  kind: props.search.kind,
                  source: props.search.source,
                  state: props.search.state,
                }}
              />
            </TabsContent>
            <TabsContent value='rules'>
              <PromotionRules userId={props.userId} />
            </TabsContent>
          </>
        )}
      </Tabs>
    </div>
  )
}

export function PromotionStarView(props: PromotionStarViewProps) {
  const { t } = useTranslation()
  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('Promotion Star view')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button
          variant='outline'
          render={<Link to='/promotion-star-admin' search={{}} />}
        >
          {t('Back to promotion profiles')}
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <PromotionAccess scope='admin'>
          <PromotionStarViewContent key={props.userId} {...props} />
        </PromotionAccess>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
