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
import type { ColumnDef } from '@tanstack/react-table'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout/components/section-page-layout'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { getPromotionProfiles } from './api'
import { PromotionAccess } from './components/promotion-access'
import { PromotionAdminDialog } from './components/promotion-admin-dialog'
import { PromotionAutoReviewDialog } from './components/promotion-auto-review-dialog'
import { PromotionUserLabel } from './components/promotion-event-cells'
import { PromotionRecordLookup } from './components/promotion-record-lookup'
import { PromotionReview } from './components/promotion-review'
import { PromotionTable } from './components/promotion-table'
import { usePromotionQuery } from './hooks/use-promotion-query'
import type { PromotionManagementSearch } from './lib/admin-view'
import { promotionTime } from './lib/format'
import type {
  PromotionAction,
  PromotionAdminProfile,
  PromotionProfile,
} from './types'

function AdminProfiles() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [pagination, setPagination] = useState({ pageIndex: 0, pageSize: 20 })
  const [dialog, setDialog] = useState<{
    action: PromotionAction
    profile?: PromotionProfile
  } | null>(null)
  const [autoPolicyProfile, setAutoPolicyProfile] =
    useState<PromotionAdminProfile | null>(null)
  const params = { p: pagination.pageIndex + 1, page_size: pagination.pageSize }
  const query = usePromotionQuery(['profiles', params], (signal) =>
    getPromotionProfiles(params, signal)
  )
  const columns: ColumnDef<PromotionAdminProfile>[] = [
    {
      accessorKey: 'user_id',
      header: t('User ID'),
      meta: { label: t('User ID'), mobileTitle: true },
    },
    {
      accessorKey: 'username',
      header: t('Name'),
      cell: ({ row }) => (
        <PromotionUserLabel
          userId={row.original.user_id}
          username={row.original.username}
          displayName={row.original.display_name}
        />
      ),
      meta: { label: t('Name') },
    },
    {
      accessorKey: 'status',
      header: t('Status'),
      cell: ({ row }) => (
        <Badge variant='outline'>
          {row.original.status === 'active' ? t('Active') : t('Suspended')}
        </Badge>
      ),
      meta: { label: t('Status') },
    },
    {
      accessorKey: 'rate_bps',
      header: t('Current commission rate'),
      cell: ({ row }) =>
        `${formatNumber(row.original.rate_bps / 100, locale)}%`,
      meta: { label: t('Current commission rate') },
    },
    {
      id: 'auto_review',
      header: t('Automatic review'),
      cell: ({ row }) => (
        <Badge variant='outline'>
          {row.original.auto_policy?.enabled ? t('Enabled') : t('Disabled')}
        </Badge>
      ),
      meta: { label: t('Automatic review') },
    },
    {
      id: 'auto_review_version',
      header: t('Policy version'),
      cell: ({ row }) =>
        formatNumber(row.original.auto_policy?.version ?? 0, locale),
      meta: { label: t('Policy version') },
    },
    {
      id: 'auto_review_effective',
      header: t('Policy effective time'),
      cell: ({ row }) =>
        promotionTime(row.original.auto_policy?.effective_at_ms ?? 0, locale),
      meta: { label: t('Policy effective time') },
    },
    {
      id: 'auto_review_operator',
      header: t('Policy operator'),
      cell: ({ row }) => {
        const operator = row.original.auto_policy?.operator_id ?? 0
        return operator > 0 ? formatNumber(operator, locale) : '—'
      },
      meta: { label: t('Policy operator') },
    },
    {
      id: 'actions',
      header: t('Actions'),
      cell: ({ row }) => (
        <div className='flex flex-wrap gap-2'>
          <Button
            variant='outline'
            size='sm'
            render={
              <Link
                to='/promotion-star-admin/$userId'
                params={{ userId: String(row.original.user_id) }}
                search={{}}
              />
            }
          >
            {t('Promotion Star view')}
          </Button>
          <Button
            variant='outline'
            size='sm'
            onClick={() => setDialog({ action: 'rate', profile: row.original })}
          >
            {t('Change commission rate')}
          </Button>
          {row.original.status === 'active' ? (
            <Button
              variant='outline'
              size='sm'
              onClick={() =>
                setDialog({ action: 'suspend', profile: row.original })
              }
            >
              {t('Suspend')}
            </Button>
          ) : (
            <Button
              variant='outline'
              size='sm'
              onClick={() =>
                setDialog({ action: 'grant', profile: row.original })
              }
            >
              {t('Re-enable')}
            </Button>
          )}
          <Button
            variant='outline'
            size='sm'
            onClick={() => setAutoPolicyProfile(row.original)}
          >
            {t('Automatic review policy')}
          </Button>
          <Button
            variant='outline'
            size='sm'
            onClick={() =>
              setDialog({ action: 'adjust', profile: row.original })
            }
          >
            {t('Append commission adjustment')}
          </Button>
        </div>
      ),
      meta: { label: t('Actions') },
    },
  ]
  return (
    <div className='space-y-4'>
      <div className='flex flex-wrap items-center justify-between gap-3'>
        <p className='text-muted-foreground text-sm'>
          {t(
            'Promotion Star is a personal capability, not an administrator role.'
          )}
        </p>
        <Button onClick={() => setDialog({ action: 'grant' })}>
          {t('Grant Promotion Star')}
        </Button>
      </div>
      {query.isError ? (
        <ErrorState
          title={t('Failed to load Promotion Star data')}
          onRetry={() => void query.refetch()}
        />
      ) : (
        <PromotionTable
          columns={columns}
          page={query.data}
          pagination={pagination}
          onPaginationChange={setPagination}
          loading={query.isPending}
          fetching={query.isFetching}
        />
      )}
      {autoPolicyProfile && (
        <PromotionAutoReviewDialog
          key={autoPolicyProfile.user_id}
          profile={autoPolicyProfile}
          onClose={() => setAutoPolicyProfile(null)}
        />
      )}
      {dialog && (
        <PromotionAdminDialog
          key={`${dialog.action}:${dialog.profile?.user_id}`}
          {...dialog}
          onClose={() => setDialog(null)}
        />
      )}
    </div>
  )
}

export function PromotionStarAdmin(props: {
  search: PromotionManagementSearch
  onSearchChange: (search: PromotionManagementSearch) => void
}) {
  const { t } = useTranslation()
  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('Promotion Star management')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <PromotionAccess scope='admin'>
          <div className='flex flex-col gap-4'>
            <PromotionRecordLookup />
            <Tabs
              value={props.search.tab ?? 'profiles'}
              onValueChange={(value) =>
                props.onSearchChange({
                  ...props.search,
                  tab: value as PromotionManagementSearch['tab'],
                })
              }
              className='gap-4'
            >
              <TabsList aria-label={t('Promotion Star management')}>
                <TabsTrigger value='profiles'>
                  {t('Promotion profiles')}
                </TabsTrigger>
                <TabsTrigger value='review'>{t('Reconciliation')}</TabsTrigger>
              </TabsList>
              <TabsContent value='profiles'>
                <AdminProfiles />
              </TabsContent>
              <TabsContent value='review'>
                <div className='flex flex-col gap-3'>
                  {props.search.review_user !== undefined && (
                    <Alert>
                      <AlertDescription className='flex flex-wrap items-center justify-between gap-2'>
                        {t('Reviewing Promotion Star #{{id}}', {
                          id: props.search.review_user,
                        })}
                        <Button
                          variant='ghost'
                          size='sm'
                          onClick={() =>
                            props.onSearchChange({
                              ...props.search,
                              tab: 'review',
                              review_user: undefined,
                              review_batch: undefined,
                            })
                          }
                        >
                          {t('Clear filter')}
                        </Button>
                      </AlertDescription>
                    </Alert>
                  )}
                  <PromotionReview
                    batchId={props.search.review_batch}
                    onBatchIdChange={(batchId) =>
                      props.onSearchChange({
                        ...props.search,
                        tab: 'review',
                        review_batch: batchId,
                      })
                    }
                    filters={{
                      ...(props.search.review_user !== undefined && {
                        user_id: props.search.review_user,
                      }),
                      ...(props.search.review_invitee !== undefined && {
                        invitee_user_id: props.search.review_invitee,
                      }),
                      ...(props.search.review_start_date && {
                        start_date: props.search.review_start_date,
                      }),
                      ...(props.search.review_end_date && {
                        end_date: props.search.review_end_date,
                      }),
                      ...(props.search.review_kind && {
                        kind: props.search.review_kind,
                      }),
                      ...(props.search.review_source && {
                        source: props.search.review_source,
                      }),
                      ...(props.search.review_reason && {
                        reason: props.search.review_reason,
                      }),
                      ...(props.search.review_state && {
                        state: props.search.review_state,
                      }),
                    }}
                    onFiltersChange={(filters) =>
                      props.onSearchChange({
                        ...props.search,
                        tab: 'review',
                        review_user: filters.user_id,
                        review_invitee: filters.invitee_user_id,
                        review_start_date: filters.start_date,
                        review_end_date: filters.end_date,
                        review_kind: filters.kind,
                        review_source: filters.source,
                        review_reason: filters.reason,
                        review_state: filters.state,
                        review_batch: undefined,
                      })
                    }
                  />
                </div>
              </TabsContent>
            </Tabs>
          </div>
        </PromotionAccess>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
