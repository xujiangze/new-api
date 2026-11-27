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
import { Link } from '@tanstack/react-router'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'

import { lookupPromotionRecord } from '../api'
import { usePromotionQuery } from '../hooks/use-promotion-query'
import type { PromotionReconciliationEvent } from '../types'
import { PromotionAmount } from './promotion-amount'
import {
  PromotionEventOutcome,
  PromotionRecordLink,
  PromotionUserLabel,
} from './promotion-event-cells'

const lookupSchema = z.object({
  record: z
    .string()
    .trim()
    .min(1, 'Enter an original record ID')
    .max(128, 'Use at most 128 characters')
    .refine(
      (value) =>
        !/\s/.test(value) &&
        [...value].every(
          (char) => char.charCodeAt(0) > 31 && char.charCodeAt(0) !== 127
        ),
      'Enter an original record ID'
    ),
})

export function PromotionRecordLookup() {
  const { t } = useTranslation()
  const [record, setRecord] = useState<string | null>(null)
  const form = useForm<z.infer<typeof lookupSchema>>({
    resolver: zodResolver(lookupSchema),
    defaultValues: { record: '' },
  })
  const query = usePromotionQuery(
    ['record-lookup', record],
    (signal) => lookupPromotionRecord(record ?? '', signal),
    record !== null
  )
  const columns: StaticDataTableColumn<PromotionReconciliationEvent>[] = [
    {
      id: 'promoter',
      header: t('Promotion Star'),
      cell: (event) => (
        <PromotionUserLabel
          userId={event.promoter_user_id}
          username={event.promoter_username}
          displayName={event.promoter_display_name}
        />
      ),
    },
    {
      id: 'invitee',
      header: t('Invitee'),
      cell: (event) => (
        <PromotionUserLabel
          userId={event.invitee_user_id}
          username={event.invitee_username}
          displayName={event.invitee_display_name}
        />
      ),
    },
    {
      id: 'kind',
      header: t('Kind'),
      cell: (event) =>
        event.kind === 'refund' ? t('Refund') : t('Consumption'),
    },
    {
      id: 'quota',
      header: t('Wallet consumption'),
      cell: (event) => <PromotionAmount value={event.quota} />,
    },
    {
      id: 'commission',
      header: t('Commission'),
      cell: (event) =>
        event.state === 'processed' ? (
          <PromotionAmount value={event.commission_quota} />
        ) : (
          '—'
        ),
    },
    {
      id: 'outcome',
      header: t('Commission determination'),
      cell: (event) => <PromotionEventOutcome event={event} />,
    },
    {
      id: 'record',
      header: t('Original record'),
      cell: (event) => <PromotionRecordLink event={event} />,
    },
    {
      id: 'view',
      header: t('Actions'),
      cell: (event) => {
        if (!event.promoter_has_profile) {
          return (
            <span className='text-muted-foreground'>
              {t('No Promotion Star profile')}
            </span>
          )
        }
        const date = new Intl.DateTimeFormat('en-CA', {
          timeZone: 'Asia/Shanghai',
          year: 'numeric',
          month: '2-digit',
          day: '2-digit',
        }).format(new Date(event.settled_at_ms || event.created_at_ms))
        const originalRecord =
          event.record_type === 'midjourney' || event.record_type === 'other'
            ? event.record_id
            : `${event.record_type}:${event.record_id}`
        return (
          <Button
            variant='outline'
            size='sm'
            render={
              <Link
                to='/promotion-star-admin/$userId'
                params={{ userId: String(event.promoter_user_id) }}
                search={{
                  tab: 'events',
                  record: originalRecord,
                  start_date: date,
                  end_date: date,
                }}
              />
            }
          >
            {t('Reconciliation details')}
          </Button>
        )
      },
    },
  ]
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Find commission by original record')}</CardTitle>
      </CardHeader>
      <CardContent className='flex flex-col gap-4'>
        <Form {...form}>
          <form
            className='flex flex-wrap items-end gap-3'
            onSubmit={form.handleSubmit((values) => {
              if (record === values.record) void query.refetch()
              else setRecord(values.record)
            })}
          >
            <FormField
              control={form.control}
              name='record'
              render={({ field }) => (
                <FormItem className='min-w-0 flex-1 basis-64'>
                  <FormLabel>{t('Original record ID')}</FormLabel>
                  <FormControl>
                    <Input
                      {...field}
                      maxLength={128}
                      placeholder={t(
                        'Request, task, drawing ID or subscription order number'
                      )}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <Button type='submit' disabled={query.isFetching}>
              {t('Search')}
            </Button>
          </form>
        </Form>
        {record !== null && (
          <div aria-live='polite' className='flex flex-col gap-3'>
            <p className='text-muted-foreground text-sm break-all'>
              {t('Results for {{record}}', { record })}
            </p>
            {query.isError && (
              <ErrorState
                title={t('Failed to load Promotion Star data')}
                onRetry={() => void query.refetch()}
              />
            )}
            {!query.isError && query.isPending && <LoadingState />}
            {!query.isError &&
              query.data &&
              (query.data.items.length > 0 ? (
                <>
                  <StaticDataTable
                    columns={columns}
                    data={query.data.items}
                    getRowKey={(event) => event.id}
                  />
                  {query.data.total > query.data.items.length && (
                    <p className='text-muted-foreground text-sm'>
                      {t(
                        'Showing the first {{count}} of {{total}} matching records. Open a Promotion Star view to narrow the results.',
                        {
                          count: query.data.items.length,
                          total: query.data.total,
                        }
                      )}
                    </p>
                  )}
                </>
              ) : (
                <EmptyState
                  title={t('No commission record found')}
                  description={t(
                    'Possible reasons: no direct inviter, subscription allowance use, a channel test, or consumption before Promotion Star recording was available. No record does not prove that no wallet charge occurred.'
                  )}
                />
              ))}
          </div>
        )}
      </CardContent>
    </Card>
  )
}
