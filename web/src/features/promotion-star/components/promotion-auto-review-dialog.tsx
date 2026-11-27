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
import { useId, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { ConfirmDialog } from '@/components/confirm-dialog'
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
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { SecureVerificationDialog } from '@/features/auth/secure-verification'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { getPromotionAutoReviewPolicy } from '../api'
import { usePromotionCommand } from '../hooks/use-promotion-command'
import { usePromotionQuery } from '../hooks/use-promotion-query'
import { promotionTime } from '../lib/format'
import type { PromotionAdminProfile, PromotionWriteCommand } from '../types'

const autoReviewSchema = z.object({
  reason: z
    .string()
    .trim()
    .min(1, 'A public reason is required')
    .max(500, 'Use at most 500 characters'),
})

type AutoReviewCommand = Extract<
  PromotionWriteCommand,
  { action: 'auto_review' }
>

export function PromotionAutoReviewDialog(props: {
  profile: PromotionAdminProfile
  onClose: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const inputId = useId()
  const command = usePromotionCommand()
  const query = usePromotionQuery(
    ['auto-review', props.profile.user_id],
    (signal) => getPromotionAutoReviewPolicy(props.profile.user_id, signal)
  )
  const [nextEnabled, setNextEnabled] = useState<boolean | null>(null)
  const [confirmation, setConfirmation] = useState<AutoReviewCommand | null>(
    null
  )
  const form = useForm<z.infer<typeof autoReviewSchema>>({
    resolver: zodResolver(autoReviewSchema),
    defaultValues: { reason: '' },
  })
  const policy = query.data
  const enabled = nextEnabled ?? policy?.enabled ?? false
  const canEnable =
    props.profile.status === 'active' && !props.profile.user_deleted
  const canSave =
    policy !== undefined &&
    enabled !== policy.enabled &&
    (!enabled || canEnable) &&
    !query.isFetching &&
    !command.busy

  return (
    <>
      <Dialog
        open={!confirmation}
        onOpenChange={(open) => {
          if (!open && !confirmation && !command.busy) props.onClose()
        }}
        title={t('Automatic review policy')}
        description={t(
          'Applies only to new events created after enabling. Historical records still require manual review.'
        )}
        footer={
          <>
            <Button
              variant='outline'
              disabled={command.busy}
              onClick={props.onClose}
            >
              {t('Cancel')}
            </Button>
            <Button type='submit' form={inputId} disabled={!canSave}>
              {t('Review change')}
            </Button>
          </>
        }
      >
        {query.isError && (
          <ErrorState
            title={t('Failed to load Promotion Star data')}
            onRetry={() => void query.refetch()}
          />
        )}
        {!query.isError && !policy && <LoadingState />}
        {!query.isError && policy && (
          <div className='space-y-4'>
            <dl className='grid gap-3 text-sm sm:grid-cols-2'>
              <div>
                <dt className='text-muted-foreground'>
                  {t('Promoter user ID')}
                </dt>
                <dd>{formatNumber(props.profile.user_id, locale)}</dd>
              </div>
              <div>
                <dt className='text-muted-foreground'>{t('Policy version')}</dt>
                <dd>{formatNumber(policy.version, locale)}</dd>
              </div>
              <div>
                <dt className='text-muted-foreground'>{t('Effective time')}</dt>
                <dd>{promotionTime(policy.effective_at_ms, locale)}</dd>
              </div>
              <div>
                <dt className='text-muted-foreground'>{t('Operator')}</dt>
                <dd>
                  {policy.operator_id > 0
                    ? formatNumber(policy.operator_id, locale)
                    : '—'}
                </dd>
              </div>
              <div>
                <dt className='text-muted-foreground'>{t('Updated at')}</dt>
                <dd>{promotionTime(policy.updated_at_ms, locale)}</dd>
              </div>
              <div className='min-w-0'>
                <dt className='text-muted-foreground'>
                  {t('Last change reason')}
                </dt>
                <dd className='break-words whitespace-pre-wrap'>
                  {policy.reason || '—'}
                </dd>
              </div>
            </dl>
            <Alert>
              <AlertDescription>
                {t(
                  'Only verified wallet receipts are eligible. Realtime, unsettled, subscription allowance and unverified records are never automatically confirmed.'
                )}
              </AlertDescription>
            </Alert>
            {!canEnable && (
              <p className='text-muted-foreground text-sm'>
                {t(
                  'Only active promotion profiles can enable automatic review. An enabled policy can always be disabled.'
                )}
              </p>
            )}
            <Form {...form}>
              <form
                id={inputId}
                className='space-y-4'
                onSubmit={form.handleSubmit((values) => {
                  if (!canSave) return
                  setConfirmation({
                    action: 'auto_review',
                    user_id: props.profile.user_id,
                    payload: {
                      enabled,
                      expected_version: policy.version,
                      reason: values.reason,
                    },
                  })
                })}
              >
                <div className='flex items-center justify-between gap-3'>
                  <Label htmlFor={`${inputId}-enabled`}>
                    {t('Enable automatic review')}
                  </Label>
                  <Switch
                    id={`${inputId}-enabled`}
                    checked={enabled}
                    onCheckedChange={setNextEnabled}
                    disabled={
                      command.busy ||
                      query.isFetching ||
                      (!canEnable && !enabled)
                    }
                  />
                </div>
                <p className='text-muted-foreground text-sm'>
                  {t(
                    'This is a pending change. The current policy is unchanged until verification and saving succeed.'
                  )}
                </p>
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
                          readOnly={command.busy}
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
      </Dialog>
      <ConfirmDialog
        open={!!confirmation && !command.verification.isActive}
        onOpenChange={(open) => {
          if (!open && !command.busy) setConfirmation(null)
        }}
        title={t('Automatic review policy')}
        desc={t(
          'Verify this promoter, policy version, new state and reason. Enabling does not review any existing backlog.'
        )}
        confirmText={t('Verify and save')}
        destructive={confirmation?.payload.enabled === false}
        isLoading={command.busy}
        handleConfirm={() => {
          if (!confirmation) return
          void command.submit(confirmation).then((saved) => {
            if (saved) props.onClose()
          })
        }}
      >
        {confirmation && (
          <dl className='space-y-2 text-sm break-words'>
            <div>
              <dt className='text-muted-foreground'>{t('Promoter user ID')}</dt>
              <dd>{formatNumber(confirmation.user_id, locale)}</dd>
            </div>
            <div>
              <dt className='text-muted-foreground'>{t('Policy version')}</dt>
              <dd>
                {formatNumber(confirmation.payload.expected_version, locale)}
              </dd>
            </div>
            <div>
              <dt className='text-muted-foreground'>
                {t('New automatic review state')}
              </dt>
              <dd>
                {confirmation.payload.enabled ? t('Enabled') : t('Disabled')}
              </dd>
            </div>
            <div>
              <dt className='text-muted-foreground'>{t('Review reason')}</dt>
              <dd className='whitespace-pre-wrap'>
                {confirmation.payload.reason}
              </dd>
            </div>
          </dl>
        )}
      </ConfirmDialog>
      <SecureVerificationDialog {...command.verification.dialogProps} />
    </>
  )
}
