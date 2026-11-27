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
import { z } from 'zod'

const promotionDate = z
  .string()
  .regex(/^\d{4}-\d{2}-\d{2}$/)
  .refine((value) => {
    const date = new Date(`${value}T00:00:00Z`)
    return (
      Number.isFinite(date.getTime()) &&
      date.getTime() > 0 &&
      date.toISOString().slice(0, 10) === value
    )
  })

export const promotionManagementSearch = z.object({
  tab: z.enum(['profiles', 'review']).optional().catch(undefined),
  review_batch: z.coerce
    .number()
    .int()
    .positive()
    .safe()
    .optional()
    .catch(undefined),
  review_user: z.coerce
    .number()
    .int()
    .positive()
    .safe()
    .optional()
    .catch(undefined),
  review_invitee: z.coerce
    .number()
    .int()
    .positive()
    .safe()
    .optional()
    .catch(undefined),
  review_start_date: promotionDate.optional().catch(undefined),
  review_end_date: promotionDate.optional().catch(undefined),
  review_kind: z.enum(['consumption', 'refund']).optional().catch(undefined),
  review_source: z
    .enum(['wallet_usage', 'subscription_balance'])
    .optional()
    .catch(undefined),
  review_state: z.enum(['review', 'provisional']).optional().catch(undefined),
  review_reason: z
    .enum([
      'batch_update',
      'settlement_unconfirmed',
      'reservation_unconfirmed',
      'realtime',
      'original_in_review',
      'unknown',
    ])
    .optional()
    .catch(undefined),
})

export const promotionAdminViewSearch = z.object({
  tab: z
    .enum(['overview', 'invitees', 'ledger', 'events', 'rules'])
    .optional()
    .catch(undefined),
  start_date: promotionDate.optional().catch(undefined),
  end_date: promotionDate.optional().catch(undefined),
  record: z
    .string()
    .trim()
    .min(1)
    .max(128)
    .refine(
      (value) =>
        !/\s/.test(value) &&
        [...value].every(
          (char) => char.charCodeAt(0) > 31 && char.charCodeAt(0) !== 127
        )
    )
    .optional()
    .catch(undefined),
  invitee_user_id: z.coerce
    .number()
    .int()
    .positive()
    .safe()
    .optional()
    .catch(undefined),
  rule_id: z.coerce
    .number()
    .int()
    .positive()
    .safe()
    .optional()
    .catch(undefined),
  kind: z.enum(['consumption', 'refund']).optional().catch(undefined),
  source: z
    .enum(['wallet_usage', 'subscription_balance'])
    .optional()
    .catch(undefined),
  state: z
    .enum(['processed', 'ignored', 'review', 'pending', 'provisional'])
    .optional()
    .catch(undefined),
})

export type PromotionAdminViewSearch = z.infer<typeof promotionAdminViewSearch>
export type PromotionManagementSearch = z.infer<
  typeof promotionManagementSearch
>
