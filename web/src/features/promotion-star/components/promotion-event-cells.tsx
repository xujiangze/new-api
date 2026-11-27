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

import { CopyButton } from '@/components/copy-button'
import { Badge } from '@/components/ui/badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { promotionTime } from '../lib/format'
import type { PromotionReconciliationEvent } from '../types'

export function PromotionUserLabel(props: {
  userId: number
  username: string
  displayName?: string
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  if (props.userId <= 0) return <span>—</span>
  return (
    <div className='min-w-0 space-y-0.5 text-sm'>
      <p className='max-w-56 wrap-anywhere whitespace-normal'>
        {props.displayName || props.username || t('Deleted user')}
      </p>
      {props.displayName && props.username && (
        <p className='text-muted-foreground max-w-56 wrap-anywhere whitespace-normal'>
          {props.username}
        </p>
      )}
      <p className='text-muted-foreground font-mono text-xs tabular-nums'>
        {t('User ID')}: {formatNumber(props.userId, locale)}
      </p>
    </div>
  )
}

export function PromotionEventOutcome(props: {
  event: PromotionReconciliationEvent
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const states: Record<string, string> = {
    processed: t('Counted'),
    ignored: t('Not counted'),
    review: t('Pending review'),
    pending: t('Processing'),
    provisional: t('Awaiting settlement'),
  }
  const reasons: Record<string, string> = {
    auto_confirmed: t('Automatically confirmed from wallet receipts'),
    admin_confirmed: t('Confirmed by an administrator'),
    admin_excluded: t('Excluded by an administrator'),
    zero_amount: t('Zero amount'),
    original_not_counted: t('Original consumption was not counted'),
    ineligible_at_settlement: t('Not eligible at settlement'),
    reservation_unconfirmed: t('Wallet reservation is unconfirmed'),
    realtime: t('Realtime wallet debit requires review'),
    original_in_review: t('Original consumption is pending review'),
    batch_update: t('Batch wallet update requires review'),
    settlement_unconfirmed: t('Settlement outcome is unconfirmed'),
  }
  let status = states[props.event.state] ?? t('Unknown')
  if (props.event.state === 'processed' && props.event.kind === 'refund') {
    status = t('Reversed')
  }
  const reason = reasons[props.event.reason] ?? t('Reason not recorded')
  return (
    <div className='max-w-80 min-w-48 space-y-1 whitespace-normal'>
      <Badge variant={props.event.state === 'review' ? 'warning' : 'outline'}>
        {status}
      </Badge>
      <p className='text-muted-foreground text-xs wrap-anywhere'>{reason}</p>
      {props.event.review_actor === 'SYSTEM' && (
        <div className='text-muted-foreground flex flex-col gap-1 text-xs'>
          <span>
            {t('Reviewed by')}: {t('System')}
          </span>
          <span>
            {t('Policy version')}:{' '}
            {formatNumber(
              props.event.auto_reviewed_policy_version ?? 0,
              locale
            )}
          </span>
          <span>
            {promotionTime(props.event.auto_reviewed_at_ms ?? null, locale)}
          </span>
        </div>
      )}
      {props.event.resolved_by > 0 && (
        <div className='space-y-1 border-t pt-1 text-xs'>
          <p className='text-muted-foreground'>{t('Reviewed by')}</p>
          <PromotionUserLabel
            userId={props.event.resolved_by}
            username={props.event.resolved_by_username}
          />
          <p className='wrap-anywhere'>
            <span className='text-muted-foreground'>
              {t('Review reason')}:{' '}
            </span>
            {props.event.resolution_reason || t('Reason not recorded')}
          </p>
        </div>
      )}
    </div>
  )
}

export function PromotionRecordLink(props: {
  event: PromotionReconciliationEvent
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  let section: 'common' | 'task' | 'drawing' | undefined
  if (props.event.record_type === 'request') section = 'common'
  if (props.event.record_type === 'task') section = 'task'
  if (props.event.record_type === 'midjourney') section = 'drawing'
  // A refund may occur long after the original record. Never limit its log
  // search to the refund day or let the log route fall back to today.
  const endTime =
    Math.max(props.event.created_at_ms, props.event.settled_at_ms, 1) +
    3_600_000
  const search = {
    startTime: 1,
    endTime,
    ...(section === 'common'
      ? { requestId: props.event.record_id }
      : { filter: props.event.record_id }),
  }
  return (
    <div className='max-w-72 min-w-40 space-y-1 whitespace-normal'>
      {props.event.additional_fee && (
        <Badge variant='outline'>{t('Additional fee')}</Badge>
      )}
      <div className='flex min-w-0 items-start gap-1'>
        <span className='min-w-0 flex-1 font-mono text-xs leading-6 wrap-anywhere'>
          {props.event.record_id || '—'}
        </span>
        {props.event.record_id && (
          <CopyButton
            value={props.event.record_id}
            className='size-6'
            iconClassName='size-3.5'
            tooltip={t('Copy record ID')}
          />
        )}
      </div>
      {section && props.event.record_id && (
        <Link
          to='/usage-logs/$section'
          params={{ section }}
          search={search}
          target='_blank'
          rel='noopener noreferrer'
          className='text-primary text-xs underline-offset-4 hover:underline'
        >
          {t('View source log')}
        </Link>
      )}
      {props.event.kind === 'refund' && props.event.original_event_id > 0 && (
        <p className='text-muted-foreground text-xs'>
          {t('Reverses event {{id}}', {
            id: formatNumber(props.event.original_event_id, locale),
          })}
        </p>
      )}
    </div>
  )
}
