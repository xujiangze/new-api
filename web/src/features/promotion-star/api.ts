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
import { api } from '@/lib/api'
import {
  createServerError,
  requireServerSuccess,
} from '@/lib/server-error-message'

import type {
  PromotionAdjustmentRecord,
  PromotionAdminProfile,
  PromotionAutoReviewPolicy,
  PromotionCommandResult,
  PromotionEventFilters,
  PromotionFilters,
  PromotionInvitee,
  PromotionLedgerRow,
  PromotionOverview,
  PromotionPage,
  PromotionPagination,
  PromotionReconciliation,
  PromotionReconciliationEvent,
  PromotionReviewBatchInput,
  PromotionReviewBatchPage,
  PromotionReviewEvent,
  PromotionReviewFilters,
  PromotionRule,
  PromotionScope,
  PromotionWriteCommand,
} from './types'

const ROOT = '/api/promotion-star'

interface Response<T> {
  success: boolean
  data: T
  message?: string
}

/** All reads stay inside the promotion capability boundary. */
async function readPromotion<T>(
  path: string,
  params: object,
  signal: AbortSignal
): Promise<T> {
  const response = await api.get<Response<T>>(`${ROOT}${path}`, {
    params,
    signal,
    // React Query owns deduplication and aborts within actor + scope.
    disableDuplicate: true,
  })
  return requireServerSuccess(response.data).data
}

export function getPromotionOverview(
  scope: PromotionScope,
  targetId: number | undefined,
  filters: PromotionFilters,
  signal: AbortSignal
): Promise<PromotionOverview> {
  const path =
    scope === 'self' ? '/overview' : `/admin/profiles/${targetId}/overview`
  return readPromotion(path, filters, signal)
}

export function getPromotionInvitees(
  scope: PromotionScope,
  targetId: number | undefined,
  filters: PromotionFilters & PromotionPagination,
  signal: AbortSignal
): Promise<PromotionPage<PromotionInvitee>> {
  const path =
    scope === 'self' ? '/invitees' : `/admin/profiles/${targetId}/invitees`
  return readPromotion(path, filters, signal)
}

export function getPromotionLedger(
  scope: PromotionScope,
  targetId: number | undefined,
  filters: PromotionFilters & PromotionPagination,
  signal: AbortSignal
): Promise<PromotionPage<PromotionLedgerRow>> {
  const path =
    scope === 'self' ? '/ledger' : `/admin/profiles/${targetId}/ledger`
  return readPromotion(path, filters, signal)
}

export function getPromotionProfiles(
  pagination: PromotionPagination,
  signal: AbortSignal
): Promise<PromotionPage<PromotionAdminProfile>> {
  return readPromotion('/admin/profiles', pagination, signal)
}

export function getPromotionProfile(
  userId: number,
  signal: AbortSignal
): Promise<PromotionAdminProfile> {
  return readPromotion(`/admin/profiles/${userId}`, {}, signal)
}

export function getPromotionReconciliationEvents(
  userId: number,
  filters: PromotionEventFilters & PromotionPagination,
  signal: AbortSignal
): Promise<PromotionPage<PromotionReconciliationEvent>> {
  return readPromotion(`/admin/profiles/${userId}/events`, filters, signal)
}

export function getPromotionAdjustments(
  userId: number,
  filters: PromotionFilters & PromotionPagination,
  signal: AbortSignal
): Promise<PromotionPage<PromotionAdjustmentRecord>> {
  return readPromotion(`/admin/profiles/${userId}/adjustments`, filters, signal)
}

export function getPromotionReconciliation(
  userId: number,
  filters: PromotionFilters,
  signal: AbortSignal
): Promise<PromotionReconciliation> {
  return readPromotion(
    `/admin/profiles/${userId}/reconciliation`,
    filters,
    signal
  )
}

export function lookupPromotionRecord(
  record: string,
  signal: AbortSignal
): Promise<{ items: PromotionReconciliationEvent[]; total: number }> {
  return readPromotion('/admin/records', { record }, signal)
}

export function getPromotionRules(
  userId: number,
  pagination: PromotionPagination,
  signal: AbortSignal
): Promise<PromotionPage<PromotionRule>> {
  return readPromotion(`/admin/profiles/${userId}/rules`, pagination, signal)
}

export function getPromotionReviewEvents(
  filters: PromotionPagination & PromotionReviewFilters,
  signal: AbortSignal
): Promise<PromotionPage<PromotionReviewEvent>> {
  return readPromotion('/admin/review-events', filters, signal)
}

export function getPromotionAutoReviewPolicy(
  userId: number,
  signal: AbortSignal
): Promise<PromotionAutoReviewPolicy> {
  return readPromotion(`/admin/profiles/${userId}/auto-review`, {}, signal)
}

export async function previewPromotionReviewBatch(
  input: PromotionReviewBatchInput,
  signal: AbortSignal
): Promise<PromotionReviewBatchPage> {
  const response = await api.post<Response<PromotionReviewBatchPage>>(
    `${ROOT}/admin/review-batches/preview`,
    input,
    { signal }
  )
  return requireServerSuccess(response.data).data
}

export function getPromotionReviewBatch(
  batchId: number,
  pagination: PromotionPagination,
  signal: AbortSignal
): Promise<PromotionReviewBatchPage> {
  return readPromotion(`/admin/review-batches/${batchId}`, pagination, signal)
}

export async function executePromotionCommand(
  command: PromotionWriteCommand,
  proofToken: string,
  signal: AbortSignal
): Promise<PromotionCommandResult> {
  const config = {
    headers: { 'X-Security-Proof': proofToken },
    singleUseAuthorization: true,
    signal,
  }
  if (command.action === 'review_batch') {
    const response = await api.post<Response<PromotionReviewBatchPage>>(
      `${ROOT}/admin/review-batches/${command.batch_id}/execute`,
      command.payload,
      config
    )
    // Partial execution is an authoritative result, not an ordinary success.
    // Keep the snapshot and item outcomes even when the envelope reports failure.
    const data = response.data.data
    if (
      data?.batch?.id === command.batch_id &&
      data.batch.snapshot_hash === command.payload.snapshot_hash &&
      data.batch.action === command.payload.action &&
      data.batch.reason === command.payload.reason &&
      Array.isArray(data.items)
    ) {
      return data
    }
    requireServerSuccess(response.data)
    throw createServerError({
      message: 'The review batch response did not match the frozen snapshot.',
    })
  }
  if (command.action === 'auto_review') {
    const response = await api.patch<Response<PromotionAutoReviewPolicy>>(
      `${ROOT}/admin/profiles/${command.user_id}/auto-review`,
      command.payload,
      config
    )
    return requireServerSuccess(response.data).data
  }
  const action = command.action === 'adjust' ? 'adjustments' : command.action
  const path =
    command.action === 'review'
      ? `${ROOT}/admin/review-events/${command.event_id}/resolve`
      : `${ROOT}/admin/profiles/${command.user_id}/${action}`
  const response =
    command.action === 'rate'
      ? await api.patch<Response<unknown>>(path, command.payload, config)
      : await api.post<Response<unknown>>(path, command.payload, config)
  requireServerSuccess(response.data)
}
