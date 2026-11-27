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
export type PromotionScope = 'self' | 'admin'
export type PromotionSection = 'overview' | 'invitees' | 'ledger'
export type PromotionAction = 'grant' | 'rate' | 'suspend' | 'adjust'

export interface PromotionProfile {
  user_id: number
  display_name?: string
  status: 'active' | 'suspended'
  rate_bps: number
  created_at_ms: number
  updated_at_ms: number
  first_activated_at_ms: number
  current_rule_id: number
}

export interface PromotionAdminProfile extends PromotionProfile {
  username: string
  display_name: string
  user_deleted: boolean
  auto_policy?: PromotionAutoReviewPolicy
}

export interface PromotionAutoReviewPolicy {
  user_id: number
  enabled: boolean
  version: number
  effective_at_ms: number
  operator_id: number
  reason: string
  updated_at_ms: number
}

/** Exact quota decimals, never used for client-side accounting. */
export interface PromotionTotals {
  wallet_consumption: string
  wallet_refund: string
  wallet_net: string
  commission: string
  adjustment: string
  commission_net: string
}

export interface PromotionOverview {
  profile: PromotionProfile
  totals: PromotionTotals
  daily: Array<PromotionTotals & { date: string }>
  updated_through: number | null
  pending_review: boolean
}

export interface PromotionInvitee extends PromotionTotals {
  user_id: number
  display_name: string
}

/** Summary grain only: date × invitee × source × rule × kind. */
export interface PromotionLedgerRow {
  id: number
  day: string
  user_id: number
  invitee_user_id: number
  invitee_name?: string
  source: string
  kind: string
  rule_id: number
  rate_bps: number
  basis_quota: string
  commission_quota: string
  public_reason: string
}

export interface PromotionRule {
  id: number
  user_id: number
  rate_bps: number
  effective_at_ms: number
  status: 'active' | 'suspended'
  reason: string
}

export interface PromotionReviewEvent {
  id: number
  event_key: string
  user_id: number
  invitee_user_id: number
  source: string
  state: string
  quota: string
  settled_at_ms: number
  updated_at_ms: number
  can_confirm?: boolean
  kind?: string
  created_at_ms?: number
  review_reason: string
}

export interface PromotionReviewFilters {
  user_id?: number
  invitee_user_id?: number
  start_date?: string
  end_date?: string
  kind?: 'consumption' | 'refund'
  source?: 'wallet_usage' | 'subscription_balance'
  reason?:
    | 'batch_update'
    | 'settlement_unconfirmed'
    | 'reservation_unconfirmed'
    | 'realtime'
    | 'original_in_review'
    | 'unknown'
  state?: 'review' | 'provisional'
}

export type PromotionReviewBatchAction = 'confirm' | 'exclude'

export type PromotionReviewBatchSelection =
  | { selection: 'ids'; event_ids: number[] }
  | { selection: 'filter'; filters: PromotionReviewFilters }

export type PromotionReviewBatchInput = PromotionReviewBatchSelection & {
  action: PromotionReviewBatchAction
  reason: string
}

export interface PromotionReviewBatchHeader {
  id: number
  snapshot_hash: string
  action: PromotionReviewBatchAction
  reason: string
  status: 'preview' | 'running' | 'paused' | 'completed'
  expires_at_ms: number
  created_at_ms: number
  authorized_at_ms: number
  total: number
  eligible_count: number
  ineligible_count: number
  consumption_quota: string
  refund_quota: string
  processed_count: number
  success_count: number
  skip_count: number
  fail_count: number
  remaining_count: number
}

export interface PromotionReviewBatchItem {
  id: number
  event_id: number
  event_key: string
  original_event_key: string
  user_id: number
  invitee_user_id: number
  kind: string
  source: string
  state: string
  quota: string
  settled_at_ms: number
  updated_at_ms: number
  can_confirm: boolean
  eligible: boolean
  ineligible_reason: string
  result: 'pending' | 'success' | 'skip' | 'fail'
  result_code: string
  result_state: string
  processed_at_ms: number
}

export interface PromotionReviewBatchPage extends PromotionPage<PromotionReviewBatchItem> {
  batch: PromotionReviewBatchHeader
}

export interface PromotionReconciliationEvent {
  id: number
  kind: string
  source: string
  state: string
  reason: string
  record_type: string
  record_id: string
  additional_fee?: boolean
  original_event_id: number
  promoter_user_id: number
  promoter_username: string
  promoter_display_name: string
  promoter_has_profile: boolean
  invitee_user_id: number
  invitee_username: string
  invitee_display_name: string
  quota: string
  commission_quota: string
  rule_id: number
  rate_bps: number
  settled_at_ms: number
  created_at_ms: number
  processed_at_ms: number
  resolved_by: number
  resolved_by_username: string
  resolution_reason: string
  auto_reviewed_at_ms?: number
  auto_reviewed_policy_version?: number
  review_actor?: string
}

export interface PromotionAdjustmentRecord {
  id: number
  day: string
  occurred_at_ms: number
  commission_quota: string
  public_reason: string
  internal_evidence: string
  operator_id: number
  operator_username: string
  operator_display_name: string
}

export interface PromotionReconciliationTotals extends PromotionTotals {
  commission_earned: string
  commission_reversed: string
}

export interface PromotionReconciliation {
  details: PromotionReconciliationTotals
  summary: PromotionReconciliationTotals
  mismatched: Array<keyof PromotionReconciliationTotals>
  counts: Record<string, number>
  stable: boolean
}

export interface PromotionEventFilters extends PromotionFilters {
  invitee_user_id?: number
  rule_id?: number
  kind?: string
  source?: string
  state?: string
  record?: string
}

export interface PromotionPage<T> {
  items: T[]
  total: number
  p: number
  page_size: number
}

export interface PromotionFilters {
  start_date: string
  end_date: string
}

export interface PromotionPagination {
  p: number
  page_size: number
}

export type PromotionCommand =
  | {
      action: 'review'
      user_id: number
      event_id: number
      event_key: string
      payload: {
        state: 'pending' | 'ignored'
        reason: string
        expected_updated_at_ms: number
        expected_quota: string
        expected_settled_at_ms: number
      }
    }
  | {
      action: 'grant' | 'rate'
      user_id: number
      payload: { rate_bps: number; reason: string }
    }
  | { action: 'suspend'; user_id: number; payload: { reason: string } }
  | {
      action: 'adjust'
      user_id: number
      payload: {
        commission_quota: string
        reason: string
        evidence: string
        idempotency_key: string
      }
    }

export type PromotionWriteCommand =
  | PromotionCommand
  | {
      action: 'auto_review'
      user_id: number
      payload: { enabled: boolean; expected_version: number; reason: string }
    }
  | {
      action: 'review_batch'
      batch_id: number
      payload: {
        snapshot_hash: string
        action: PromotionReviewBatchAction
        reason: string
      }
    }

export type PromotionCommandResult =
  | PromotionAutoReviewPolicy
  | PromotionReviewBatchPage
  | undefined
