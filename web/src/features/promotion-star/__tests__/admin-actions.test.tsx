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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { AxiosError, type AxiosResponse } from 'axios'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { PromotionStarAdmin } from '../admin'
import { PromotionAccess } from '../components/promotion-access'
import { PromotionAdminDialog } from '../components/promotion-admin-dialog'
import { PromotionAutoReviewDialog } from '../components/promotion-auto-review-dialog'
import { PromotionReconciliation } from '../components/promotion-reconciliation'
import { PromotionReview } from '../components/promotion-review'
import { PromotionReviewBatchDialog } from '../components/promotion-review-batch-dialog'
import { promotionManagementSearch } from '../lib/admin-view'
import type {
  PromotionProfile,
  PromotionAutoReviewPolicy,
  PromotionReconciliation as ReconciliationResult,
  PromotionReconciliationEvent,
  PromotionReviewBatchPage,
  PromotionReviewEvent,
} from '../types'

const profile: PromotionProfile = {
  user_id: 18,
  status: 'active',
  rate_bps: 1250,
  created_at_ms: 1,
  updated_at_ms: 1,
  first_activated_at_ms: 1,
  current_rule_id: 3,
}
const reconciliationEvent: PromotionReconciliationEvent = {
  id: 31,
  kind: 'refund',
  source: 'wallet_usage',
  state: 'processed',
  reason: 'admin_confirmed',
  record_type: 'request',
  record_id: 'req-original',
  original_event_id: 29,
  promoter_user_id: 18,
  promoter_username: 'promoter-eighteen',
  promoter_display_name: 'Partner Eighteen',
  promoter_has_profile: true,
  invitee_user_id: 21,
  invitee_username: 'invitee-twenty-one',
  invitee_display_name: 'Direct Invitee',
  quota: '-500000.25',
  commission_quota: '-62500.03125',
  rule_id: 3,
  rate_bps: 1250,
  settled_at_ms: 1795305600000,
  created_at_ms: 1795305600000,
  processed_at_ms: 1795305600100,
  resolved_by: 0,
  resolved_by_username: '',
  resolution_reason: '',
}
let client: QueryClient

async function renderAdminPage(path: string, children?: React.ReactNode) {
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const management = createRoute({
    getParentRoute: () => auth,
    path: '/promotion-star-admin/',
    validateSearch: promotionManagementSearch,
  })
  const target = createRoute({
    getParentRoute: () => root,
    path: '/promotion-star-admin/$userId',
  })
  const logs = createRoute({
    getParentRoute: () => root,
    path: '/usage-logs/$section',
  })
  const reconciliation = createRoute({
    getParentRoute: () => root,
    path: '/reconciliation',
    component: () => (
      <PromotionAccess scope='admin'>{children}</PromotionAccess>
    ),
  })
  const router = createRouter({
    routeTree: root.addChildren([
      auth.addChildren([
        management.update({
          component: function PromotionManagementRoute() {
            const search = management.useSearch()
            const navigate = management.useNavigate()
            return (
              <PromotionStarAdmin
                search={search}
                onSearchChange={(next) =>
                  void navigate({
                    from: '/promotion-star-admin/',
                    to: '/promotion-star-admin',
                    search: next,
                  })
                }
              />
            )
          },
        }),
      ]),
      target,
      logs,
      reconciliation,
    ]),
    history: createMemoryHistory({ initialEntries: [path] }),
  })
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return router
}

function renderAdmin(children: React.ReactNode) {
  return render(
    <QueryClientProvider client={client}>
      <PromotionAccess scope='admin'>{children}</PromotionAccess>
    </QueryClientProvider>
  )
}

function verificationRequirements(scope: string) {
  return {
    data: {
      success: true,
      data: {
        scope,
        methods: [{ method: '2fa', available: true }],
        oauth_providers: [],
        password_encryption_enabled: false,
      },
    },
  }
}

function mockVerification(scope: string) {
  vi.spyOn(api, 'get').mockResolvedValue(verificationRequirements(scope))
  return vi.spyOn(api, 'post').mockImplementation(async (url) => {
    if (url === '/api/verify') {
      return {
        data: {
          success: true,
          data: {
            proof_token: 'single-use-proof',
            scope,
            method: '2fa',
            expires_at: Math.floor(Date.now() / 1000) + 60,
          },
        },
      }
    }
    return { data: { success: true } }
  })
}

function reviewBatchFixture(id: number): PromotionReviewBatchPage {
  return {
    batch: {
      id,
      snapshot_hash: `snapshot-${id}`,
      action: 'confirm',
      reason: `Receipt investigation for batch ${id}`,
      status: 'preview',
      expires_at_ms: Date.now() + 600000,
      created_at_ms: 1795305600000,
      authorized_at_ms: 0,
      total: 1,
      eligible_count: 1,
      ineligible_count: 0,
      consumption_quota: '500000.25',
      refund_quota: '0',
      processed_count: 0,
      success_count: 0,
      skip_count: 0,
      fail_count: 0,
      remaining_count: 1,
    },
    items: [],
    total: 1,
    p: 1,
    page_size: 20,
  }
}

function mockReviewBatchReads() {
  return vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    if (url === '/api/verify/methods') {
      return verificationRequirements('admin.promotion_star.review_batch')
    }
    if (url === '/api/promotion-star/admin/review-events') {
      const params: { p?: number } = config?.params ?? {}
      return {
        data: {
          success: true,
          data: {
            items: [
              {
                id: params.p === 2 ? 6 : 5,
                event_key: 'request:review-receipt',
                user_id: 18,
                invitee_user_id: 21,
                kind: 'consumption',
                source: 'wallet_usage',
                state: 'review',
                quota: '500000.25',
                settled_at_ms: 1795305600000,
                updated_at_ms: 1795305600100,
                can_confirm: true,
                review_reason: 'Funding requires reconciliation',
              },
            ],
            total: 21,
            p: params.p ?? 1,
            page_size: 20,
          },
        },
      }
    }
    if (url.startsWith('/api/promotion-star/admin/review-batches/')) {
      return {
        data: {
          success: true,
          data: reviewBatchFixture(Number(url.split('/').at(-1))),
        },
      }
    }
    throw new Error(`Unexpected review read: ${url}`)
  })
}

async function verify() {
  await userEvent.type(
    await screen.findByLabelText('Authenticator code or backup code'),
    '123456'
  )
  await userEvent.click(screen.getByRole('button', { name: 'Verify' }))
}

beforeEach(() => {
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  useAuthStore.getState().auth.setUser({ id: 1, username: 'admin', role: 100 })
})
afterEach(() => {
  cleanup()
  client.clear()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

it('management looks up original records only on submit and shows the credited partner, refund and dated deep links', async () => {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/promotion-star/admin/profiles') {
      return {
        data: {
          success: true,
          data: {
            items: [
              {
                ...profile,
                username: 'managed-user',
                display_name: 'Managed Profile',
                user_deleted: false,
              },
            ],
            total: 1,
            p: 1,
            page_size: 20,
          },
        },
      }
    }
    if (url === '/api/promotion-star/admin/records') {
      return {
        data: {
          success: true,
          data: { items: [reconciliationEvent], total: 1 },
        },
      }
    }
    throw new Error(`Unexpected promotion read: ${url}`)
  })
  await renderAdminPage('/promotion-star-admin')
  const profileRow = await screen.findByRole('row', { name: /managed-user/ })
  expect(
    within(profileRow).getByRole('button', { name: 'Promotion Star view' })
  ).toHaveAttribute('href', '/promotion-star-admin/18')
  expect(
    get.mock.calls.filter(
      ([url]) => url === '/api/promotion-star/admin/records'
    )
  ).toHaveLength(0)
  await userEvent.click(screen.getByRole('button', { name: 'Search' }))
  expect(await screen.findByText('Enter an original record ID')).toBeVisible()
  expect(
    get.mock.calls.filter(
      ([url]) => url === '/api/promotion-star/admin/records'
    )
  ).toHaveLength(0)

  await userEvent.type(
    screen.getByLabelText('Original record ID'),
    'request:req-original'
  )
  await userEvent.click(screen.getByRole('button', { name: 'Search' }))
  const row = await screen.findByRole('row', { name: /Partner Eighteen/ })
  expect(within(row).getByText('promoter-eighteen')).toBeVisible()
  expect(within(row).getByText('Direct Invitee')).toBeVisible()
  expect(within(row).getByText('Refund')).toBeVisible()
  expect(within(row).getByText('Reversed')).toBeVisible()
  expect(within(row).getByText('req-original')).toBeVisible()
  expect(within(row).getByText('Reverses event 29')).toBeVisible()
  expect(get).toHaveBeenCalledWith(
    '/api/promotion-star/admin/records',
    expect.objectContaining({
      params: { record: 'request:req-original' },
      signal: expect.any(AbortSignal),
    })
  )
  const details = within(row).getByRole('button', {
    name: 'Reconciliation details',
  })
  const detailsUrl = new URL(
    details.getAttribute('href') ?? '',
    'https://console.example'
  )
  expect(detailsUrl.pathname).toBe('/promotion-star-admin/18')
  expect(Object.fromEntries(detailsUrl.searchParams)).toEqual({
    tab: 'events',
    record: 'request:req-original',
    start_date: '2026-11-22',
    end_date: '2026-11-22',
  })
  const source = within(row).getByRole('link', { name: 'View source log' })
  const sourceUrl = new URL(
    source.getAttribute('href') ?? '',
    'https://console.example'
  )
  expect(source).toHaveAttribute('target', '_blank')
  expect(source).toHaveAttribute('rel', 'noopener noreferrer')
  expect(sourceUrl.pathname).toBe('/usage-logs/common')
  expect(Object.fromEntries(sourceUrl.searchParams)).toEqual({
    requestId: 'req-original',
    startTime: '1',
    endTime: '1795309200000',
  })
})

it('empty record lookup does not imply an uncharged wallet and failures remain retryable errors', async () => {
  let recordReads = 0
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/promotion-star/admin/profiles') {
      return {
        data: {
          success: true,
          data: { items: [], total: 0, p: 1, page_size: 20 },
        },
      }
    }
    if (url === '/api/promotion-star/admin/records') {
      recordReads += 1
      if (recordReads === 2) {
        return { data: { success: false, message: 'Lookup unavailable' } }
      }
      return { data: { success: true, data: { items: [], total: 0 } } }
    }
    throw new Error(`Unexpected promotion read: ${url}`)
  })
  await renderAdminPage('/promotion-star-admin')
  await screen.findByText('No records')
  await userEvent.type(
    screen.getByLabelText('Original record ID'),
    'request:not-recorded'
  )
  await userEvent.click(screen.getByRole('button', { name: 'Search' }))
  expect(await screen.findByText('No commission record found')).toBeVisible()
  expect(
    screen.getByText(
      /No record does not prove that no wallet charge occurred\./
    )
  ).toBeVisible()
  await userEvent.clear(screen.getByLabelText('Original record ID'))
  await userEvent.type(
    screen.getByLabelText('Original record ID'),
    'task:unavailable'
  )
  await userEvent.click(screen.getByRole('button', { name: 'Search' }))
  expect(
    await screen.findByText('Failed to load Promotion Star data')
  ).toBeVisible()
  expect(
    screen.queryByText('No commission record found')
  ).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
  expect(await screen.findByText('No commission record found')).toBeVisible()
  expect(get).toHaveBeenLastCalledWith(
    '/api/promotion-star/admin/records',
    expect.objectContaining({ params: { record: 'task:unavailable' } })
  )
})

it('the review target is sent only while selected and clearing it removes the filter and old rows', async () => {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    if (url !== '/api/promotion-star/admin/review-events') {
      throw new Error(`Unexpected promotion read: ${url}`)
    }
    const params: { user_id?: number } = config?.params ?? {}
    const filtered = params.user_id === 18
    return {
      data: {
        success: true,
        data: {
          items: [
            {
              id: filtered ? 1 : 2,
              event_key: filtered
                ? 'private-filtered-key'
                : 'private-unfiltered-key',
              user_id: filtered ? 18 : 22,
              invitee_user_id: 21,
              source: 'wallet_usage',
              state: 'provisional',
              quota: '0',
              settled_at_ms: 0,
              updated_at_ms: 1795305600100,
              review_reason: filtered
                ? 'Selected partner review'
                : 'All partners review',
            },
          ],
          total: 1,
          p: 1,
          page_size: 20,
        },
      },
    }
  })
  const router = await renderAdminPage(
    '/promotion-star-admin?tab=review&review_user=18'
  )
  expect(await screen.findByText('Selected partner review')).toBeVisible()
  expect(screen.getByText('Reviewing Promotion Star #18')).toBeVisible()
  expect(get).toHaveBeenCalledWith(
    '/api/promotion-star/admin/review-events',
    expect.objectContaining({ params: { p: 1, page_size: 20, user_id: 18 } })
  )
  await userEvent.click(screen.getByRole('button', { name: 'Clear filter' }))
  expect(await screen.findByText('All partners review')).toBeVisible()
  expect(screen.queryByText('Selected partner review')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Clear filter' })
  ).not.toBeInTheDocument()
  expect(router.state.location.search).toEqual({ tab: 'review' })
  expect(get).toHaveBeenLastCalledWith(
    '/api/promotion-star/admin/review-events',
    expect.objectContaining({ params: { p: 1, page_size: 20 } })
  )
})

it('reconciliation compares server exact totals only on demand and never presents invalidated or unstable results as a match', async () => {
  const filters = { start_date: '2026-11-01', end_date: '2026-11-22' }
  const comparison: ReconciliationResult = {
    details: {
      wallet_consumption: '500000.25',
      wallet_refund: '125000.125',
      wallet_net: '9007199254740993.125',
      commission_earned: '62500.03125',
      commission_reversed: '15625.015625',
      commission: '46875.015625',
      adjustment: '-0.0001',
      commission_net: '46875.015525',
    },
    summary: {
      wallet_consumption: '500000.25',
      wallet_refund: '125000.125',
      wallet_net: '9007199254740993.375',
      commission_earned: '62500.03125',
      commission_reversed: '15625.015625',
      commission: '46875.015625',
      adjustment: '-0.0002',
      commission_net: '46875.015425',
    },
    mismatched: ['wallet_net', 'adjustment', 'commission_net'],
    counts: { processed: 1, ignored: 1, review: 2, pending: 3, provisional: 4 },
    stable: true,
  }
  let checks = 0
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/promotion-star/admin/profiles/18/reconciliation') {
      checks += 1
      return {
        data: {
          success: true,
          data:
            checks === 1
              ? comparison
              : { ...comparison, stable: false, mismatched: [] },
        },
      }
    }
    if (url === '/api/promotion-star/admin/profiles/18/events') {
      return {
        data: {
          success: true,
          data: { items: [reconciliationEvent], total: 1, p: 1, page_size: 20 },
        },
      }
    }
    if (url === '/api/promotion-star/admin/profiles/18/adjustments') {
      return {
        data: {
          success: true,
          data: { items: [], total: 0, p: 1, page_size: 20 },
        },
      }
    }
    throw new Error(`Unexpected promotion read: ${url}`)
  })
  await renderAdminPage(
    '/reconciliation',
    <PromotionReconciliation
      userId={18}
      filters={filters}
      record='request:req-original'
      initialFilters={{ invitee_user_id: 21, kind: 'refund' }}
    />
  )
  await screen.findByText('req-original')
  expect(screen.getByText('Totals have not been checked')).toBeVisible()
  expect(
    get.mock.calls.filter(([url]) => url.endsWith('/reconciliation'))
  ).toHaveLength(0)
  expect(get).toHaveBeenCalledWith(
    '/api/promotion-star/admin/profiles/18/events',
    expect.objectContaining({
      params: {
        ...filters,
        p: 1,
        page_size: 20,
        record: 'request:req-original',
        invitee_user_id: 21,
        kind: 'refund',
      },
    })
  )
  await userEvent.click(screen.getByRole('button', { name: 'Check totals' }))
  expect(await screen.findByText('Totals differ')).toBeVisible()
  const table = screen.getByRole('table', { name: 'Reconciliation totals' })
  const mismatch = within(table).getByRole('row', {
    name: /Net wallet consumption/,
  })
  expect(within(mismatch).getByTitle('9007199254740993.125')).toHaveTextContent(
    '9007199254740993.125 quota units (exact)'
  )
  expect(within(mismatch).getByTitle('9007199254740993.375')).toHaveTextContent(
    '9007199254740993.375 quota units (exact)'
  )
  expect(within(mismatch).getByText('Mismatch')).toBeVisible()
  expect(mismatch).toHaveClass('text-destructive')
  const smallMismatch = within(table).getByRole('row', {
    name: /Commission adjustments/,
  })
  expect(
    within(smallMismatch).getByText('-0.0001 quota units (exact)')
  ).toBeVisible()
  expect(
    within(smallMismatch).getByText('-0.0002 quota units (exact)')
  ).toBeVisible()
  expect(within(smallMismatch).getByText('Mismatch')).toBeVisible()
  expect(smallMismatch).toHaveClass('text-destructive')
  expect(
    screen.getByText(
      'Only counted consumption, reversed refunds and commission adjustments enter the comparison. Other outcomes are shown as record counts only.'
    )
  ).toBeVisible()
  expect(get).toHaveBeenCalledWith(
    '/api/promotion-star/admin/profiles/18/reconciliation',
    expect.objectContaining({ params: filters })
  )

  await act(async () => {
    await client.invalidateQueries({ queryKey: ['promotion-star', 1, 'admin'] })
  })
  expect(
    await screen.findByText('Data changed after the last check')
  ).toBeVisible()
  expect(
    screen.queryByRole('table', { name: 'Reconciliation totals' })
  ).not.toBeInTheDocument()
  expect(screen.queryByText('Totals differ')).not.toBeInTheDocument()
  expect(
    get.mock.calls.filter(([url]) => url.endsWith('/reconciliation'))
  ).toHaveLength(1)
  await userEvent.click(screen.getByRole('button', { name: 'Recheck totals' }))
  expect(await screen.findByText('Processing; recheck totals')).toBeVisible()
  expect(
    screen.getByText(
      'Data changed while totals were being checked. Recheck after processing finishes; differences are not confirmed.'
    )
  ).toBeVisible()
  expect(screen.queryByText('Totals match')).not.toBeInTheDocument()
  const unstable = screen.getByRole('table', { name: 'Reconciliation totals' })
  expect(within(unstable).getAllByText('Comparison pending')).toHaveLength(8)
  expect(within(unstable).queryByText('Match')).not.toBeInTheDocument()
  expect(
    get.mock.calls.filter(([url]) => url.endsWith('/reconciliation'))
  ).toHaveLength(2)
})

it('review selection is cleared by paging or draft edits and all-filtered preview freezes only the applied filters', async () => {
  const event: PromotionReviewEvent = {
    id: 5,
    event_key: 'private-selected-event',
    user_id: 18,
    invitee_user_id: 21,
    source: 'wallet_usage',
    kind: 'consumption',
    state: 'review',
    quota: '500000.25',
    settled_at_ms: 1795305600000,
    updated_at_ms: 1795305600100,
    can_confirm: true,
    review_reason: 'Verified receipt awaiting review',
  }
  let resolveFetch!: (response: { data: object }) => void
  const pendingFetch = new Promise<{ data: object }>((resolve) => {
    resolveFetch = resolve
  })
  let fetchPending = false
  const get = vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    if (url !== '/api/promotion-star/admin/review-events') {
      throw new Error(`Unexpected review read: ${url}`)
    }
    if (fetchPending) return pendingFetch
    const params: { p?: number } = config?.params ?? {}
    return {
      data: {
        success: true,
        data: {
          items: [{ ...event, id: params.p === 2 ? 6 : 5 }],
          total: 21,
          p: params.p ?? 1,
          page_size: 20,
        },
      },
    }
  })
  renderAdmin(<PromotionReview userId={18} />)
  await screen.findByRole('checkbox', { name: 'Select event 5' })
  fetchPending = true
  act(() => {
    void client.invalidateQueries({ queryKey: ['promotion-star', 1, 'admin'] })
  })
  await waitFor(() =>
    expect(
      screen.getByRole('checkbox', { name: 'Select event 5' })
    ).toHaveAttribute('aria-disabled', 'true')
  )
  expect(
    screen.getByRole('button', { name: 'Select all filtered records' })
  ).toBeDisabled()
  await userEvent.click(
    screen.getByRole('checkbox', { name: 'Select event 5' })
  )
  expect(
    screen.getByRole('checkbox', { name: 'Select event 5' })
  ).not.toBeChecked()
  fetchPending = false
  await act(async () => {
    resolveFetch({
      data: {
        success: true,
        data: { items: [event], total: 21, p: 1, page_size: 20 },
      },
    })
  })
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Select all filtered records' })
    ).toBeEnabled()
  )
  await userEvent.click(
    screen.getByRole('checkbox', { name: 'Select event 5' })
  )
  expect(
    await screen.findByRole('toolbar', {
      name: 'Bulk actions for 1 selected records',
    })
  ).toBeVisible()
  await userEvent.click(screen.getByRole('button', { name: 'Go to next page' }))
  expect(
    await screen.findByRole('checkbox', { name: 'Select event 6' })
  ).not.toBeChecked()
  expect(
    screen.queryByRole('button', { name: 'Preview bulk confirmation' })
  ).not.toBeInTheDocument()
  await userEvent.click(
    screen.getByRole('checkbox', { name: 'Select event 6' })
  )
  await userEvent.type(screen.getByLabelText('Invitee user ID'), '21')
  expect(
    screen.getByRole('checkbox', { name: 'Select event 6' })
  ).not.toBeChecked()
  expect(
    screen.queryByRole('button', { name: 'Preview bulk confirmation' })
  ).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Search' }))
  await waitFor(() =>
    expect(get).toHaveBeenLastCalledWith(
      '/api/promotion-star/admin/review-events',
      expect.objectContaining({
        params: { user_id: 18, invitee_user_id: 21, p: 1, page_size: 20 },
      })
    )
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Select all filtered records' })
  )
  await userEvent.type(screen.getByLabelText('Promoter user ID'), '9')
  expect(
    screen.queryByRole('button', { name: 'Preview bulk confirmation' })
  ).not.toBeInTheDocument()
  await userEvent.click(
    screen.getByRole('button', { name: 'Select all filtered records' })
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Preview bulk confirmation' })
  )
  const preview = await screen.findByRole('dialog', {
    name: 'Bulk reconciliation confirmation',
  })
  expect(within(preview).getByText('All filtered records: 21')).toBeVisible()
  expect(within(preview).getByText('Promoter user ID')).toBeVisible()
  expect(within(preview).getByText('18')).toBeVisible()
  expect(within(preview).getByText('Invitee user ID')).toBeVisible()
  expect(within(preview).getByText('21')).toBeVisible()
  expect(within(preview).queryByText('189')).not.toBeInTheDocument()
  await userEvent.click(within(preview).getByRole('button', { name: 'Cancel' }))
  expect(
    screen.queryByRole('button', { name: 'Preview bulk confirmation' })
  ).not.toBeInTheDocument()
  await userEvent.click(
    screen.getByRole('button', { name: 'Select all filtered records' })
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Preview bulk confirmation' })
  )
  const post = vi
    .spyOn(api, 'post')
    .mockRejectedValue(new Error('Preview unavailable'))
  await userEvent.type(
    screen.getByLabelText('Review reason'),
    'Freeze applied partner filters'
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Create batch preview' })
  )
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/promotion-star/admin/review-batches/preview',
      {
        selection: 'filter',
        filters: { user_id: 18, invitee_user_id: 21 },
        action: 'confirm',
        reason: 'Freeze applied partner filters',
      },
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    )
  )
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Create batch preview' })
    ).toBeEnabled()
  )
  expect(screen.queryByText('Review snapshot')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Review batch execution' })
  ).not.toBeInTheDocument()
})

it('batch history controls created previews through Back, Forward, refresh and direct URL changes without resetting the review list', async () => {
  const get = mockReviewBatchReads()
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: reviewBatchFixture(41) },
  })
  const router = await renderAdminPage(
    '/promotion-star-admin?tab=review&review_batch=52'
  )
  await screen.findByText('Batch 52')
  await userEvent.click(screen.getAllByRole('button', { name: 'Close' })[0])
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  await userEvent.click(screen.getByRole('button', { name: 'Go to next page' }))
  await screen.findByRole('checkbox', { name: 'Select event 6' })
  await userEvent.type(screen.getByLabelText('Invitee user ID'), '22')
  await userEvent.click(
    screen.getByRole('checkbox', { name: 'Select event 6' })
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Preview bulk confirmation' })
  )
  await userEvent.type(
    screen.getByLabelText('Review reason'),
    'Receipt investigation for batch 41'
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Create batch preview' })
  )
  await screen.findByText('Batch 41')
  await waitFor(() =>
    expect(router.state.location.search.review_batch).toBe(41)
  )
  const savedUrl = router.state.location.href

  await act(async () => router.history.back())
  await waitFor(() =>
    expect(router.state.location.search.review_batch).toBeUndefined()
  )
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  expect(screen.getByLabelText('Invitee user ID')).toHaveValue('22')
  expect(screen.getByRole('checkbox', { name: 'Select event 6' })).toBeVisible()

  await act(async () => router.history.back())
  expect(await screen.findByText('Batch 52')).toBeVisible()
  expect(router.state.location.search.review_batch).toBe(52)
  expect(
    screen.queryByText('Receipt investigation for batch 41')
  ).not.toBeInTheDocument()
  await act(async () => router.history.forward())
  await waitFor(() =>
    expect(router.state.location.search.review_batch).toBeUndefined()
  )
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  await act(async () => router.history.forward())
  expect(await screen.findByText('Batch 41')).toBeVisible()
  expect(router.state.location.search.review_batch).toBe(41)

  cleanup()
  client.clear()
  const restored = await renderAdminPage(savedUrl)
  expect(await screen.findByText('Batch 41')).toBeVisible()
  await act(async () => {
    await restored.navigate({
      to: '/promotion-star-admin',
      search: { tab: 'review', review_batch: 52 },
    })
  })
  expect(await screen.findByText('Batch 52')).toBeVisible()
  expect(screen.queryByText('Batch 41')).not.toBeInTheDocument()
  await act(async () => {
    await restored.navigate({
      to: '/promotion-star-admin',
      search: { tab: 'review' },
    })
  })
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  expect(get).toHaveBeenCalledWith(
    '/api/promotion-star/admin/review-events',
    expect.objectContaining({ params: { p: 2, page_size: 20 } })
  )
})

it('a URL batch change cancels a pending preview and its late result cannot change the URL or cache', async () => {
  mockReviewBatchReads()
  let resolvePreview!: (response: { data: object }) => void
  const pending = new Promise<{ data: object }>((resolve) => {
    resolvePreview = resolve
  })
  const post = vi.spyOn(api, 'post').mockReturnValue(pending)
  const router = await renderAdminPage('/promotion-star-admin?tab=review')
  await userEvent.click(
    await screen.findByRole('checkbox', { name: 'Select event 5' })
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Preview bulk confirmation' })
  )
  await userEvent.type(
    screen.getByLabelText('Review reason'),
    'Receipt investigation for batch 41'
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Create batch preview' })
  )
  await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
  const signal = post.mock.calls[0][2]?.signal
  await act(async () => {
    await router.navigate({
      to: '/promotion-star-admin',
      search: { tab: 'review', review_batch: 52 },
    })
  })
  expect(await screen.findByText('Batch 52')).toBeVisible()
  expect(signal?.aborted).toBe(true)
  await act(async () =>
    resolvePreview({ data: { success: true, data: reviewBatchFixture(41) } })
  )
  expect(router.state.location.search.review_batch).toBe(52)
  expect(screen.queryByText('Batch 41')).not.toBeInTheDocument()
  expect(
    client
      .getQueryCache()
      .findAll({ queryKey: ['promotion-star', 1, 'admin', 'review-batch', 41] })
  ).toHaveLength(0)
})

it('direct batch switching cancels an older detail request before a late response can display its snapshot', async () => {
  const get = mockReviewBatchReads()
  const read = get.getMockImplementation()
  if (!read) throw new Error('Review reads must be configured')
  let resolveBatch!: (response: { data: object }) => void
  const pending = new Promise<{ data: object }>((resolve) => {
    resolveBatch = resolve
  })
  get.mockImplementation((url, config) =>
    url.endsWith('/52') ? pending : read(url, config)
  )
  const router = await renderAdminPage(
    '/promotion-star-admin?tab=review&review_batch=52'
  )
  await waitFor(() =>
    expect(get).toHaveBeenCalledWith(
      '/api/promotion-star/admin/review-batches/52',
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    )
  )
  const signal = get.mock.calls.find(([url]) => url.endsWith('/52'))?.[1]
    ?.signal
  await act(async () => {
    await router.navigate({
      to: '/promotion-star-admin',
      search: { tab: 'review', review_batch: 41 },
    })
  })
  expect(await screen.findByText('Batch 41')).toBeVisible()
  await act(async () =>
    resolveBatch({ data: { success: true, data: reviewBatchFixture(52) } })
  )
  expect(signal?.aborted).toBe(true)
  expect(
    screen.queryByText('Receipt investigation for batch 52')
  ).not.toBeInTheDocument()
  expect(router.state.location.search.review_batch).toBe(41)
  expect(
    client
      .getQueryCache()
      .findAll({ queryKey: ['promotion-star', 1, 'admin', 'review-batch', 52] })
  ).toHaveLength(0)
})

it('clearing the URL during batch verification cancels it and a late proof never executes or reopens the batch', async () => {
  mockReviewBatchReads()
  let resolveProof!: (response: { data: object }) => void
  const pending = new Promise<{ data: object }>((resolve) => {
    resolveProof = resolve
  })
  const post = vi.spyOn(api, 'post').mockReturnValue(pending)
  const router = await renderAdminPage(
    '/promotion-star-admin?tab=review&review_batch=52'
  )
  await screen.findByText('Batch 52')
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Review batch execution' })
    ).toBeEnabled()
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Review batch execution' })
  )
  await userEvent.click(
    await screen.findByRole('button', { name: 'Verify and execute batch' })
  )
  await verify()
  await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
  const signal = post.mock.calls[0][2]?.signal
  await act(async () => {
    await router.navigate({
      to: '/promotion-star-admin',
      search: { tab: 'review' },
    })
  })
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  expect(signal?.aborted).toBe(true)
  await act(async () =>
    resolveProof({
      data: {
        success: true,
        data: {
          proof_token: 'late-single-use-proof',
          scope: 'admin.promotion_star.review_batch',
          method: '2fa',
          expires_at: Math.floor(Date.now() / 1000) + 60,
        },
      },
    })
  )
  expect(
    post.mock.calls.filter(([url]) => url.endsWith('/execute'))
  ).toHaveLength(0)
  expect(router.state.location.search.review_batch).toBeUndefined()
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
})

it('bulk review binds a frozen snapshot to verification and retains partial outcomes instead of reporting complete success', async () => {
  const scope = 'admin.promotion_star.review_batch'
  const post = mockVerification(scope)
  const snapshot: PromotionReviewBatchPage = {
    batch: {
      id: 41,
      snapshot_hash: 'frozen-review-snapshot',
      action: 'confirm',
      reason: 'Verified receipt batch',
      status: 'preview',
      expires_at_ms: Date.now() + 600000,
      created_at_ms: 1795305600000,
      authorized_at_ms: 0,
      total: 4,
      eligible_count: 3,
      ineligible_count: 1,
      consumption_quota: '9007199254740994.125',
      refund_quota: '500000.25',
      processed_count: 0,
      success_count: 0,
      skip_count: 0,
      fail_count: 0,
      remaining_count: 4,
    },
    items: [5, 6, 7, 8].map((id) => ({
      id,
      event_id: id,
      event_key: `private-event-${id}`,
      original_event_key: '',
      user_id: 18,
      invitee_user_id: 21,
      kind: id === 7 ? 'refund' : 'consumption',
      source: 'wallet_usage',
      state: id === 6 ? 'provisional' : 'review',
      quota: id === 7 ? '500000.25' : '9007199254740993.125',
      settled_at_ms: id === 6 ? 0 : 1795305600000,
      updated_at_ms: 1795305600100,
      can_confirm: id !== 6,
      eligible: id !== 6,
      ineligible_reason: id === 6 ? 'unsettled' : '',
      result: 'pending',
      result_code: '',
      result_state: '',
      processed_at_ms: 0,
    })),
    total: 4,
    p: 1,
    page_size: 20,
  }
  let serverPage = snapshot
  vi.mocked(api.get).mockImplementation(async (url) => {
    if (url === '/api/verify/methods') return verificationRequirements(scope)
    if (url === '/api/promotion-star/admin/review-batches/41') {
      return { data: { success: true, data: serverPage } }
    }
    throw new Error(`Unexpected batch read: ${url}`)
  })
  post.mockImplementation(async (url) => {
    if (url === '/api/promotion-star/admin/review-batches/preview') {
      return { data: { success: true, data: snapshot } }
    }
    if (url === '/api/verify') {
      return {
        data: {
          success: true,
          data: {
            proof_token: 'single-use-proof',
            scope,
            method: '2fa',
            expires_at: Math.floor(Date.now() / 1000) + 60,
          },
        },
      }
    }
    if (url === '/api/promotion-star/admin/review-batches/41/execute') {
      serverPage = {
        ...snapshot,
        batch: {
          ...snapshot.batch,
          status: 'paused',
          authorized_at_ms: 1795305601000,
          processed_count: 3,
          success_count: 1,
          skip_count: 1,
          fail_count: 1,
          remaining_count: 1,
        },
        items: snapshot.items.map((item) => {
          if (item.event_id === 5) {
            return { ...item, result: 'success', result_state: 'pending' }
          }
          if (item.event_id === 6) {
            return { ...item, result: 'skip', result_code: 'unsettled' }
          }
          if (item.event_id === 7) {
            return { ...item, result: 'fail', result_code: 'refund_exceeded' }
          }
          return item
        }),
      }
      return {
        data: {
          success: false,
          message: 'Execution interrupted',
          data: serverPage,
        },
      }
    }
    throw new Error(`Unexpected batch write: ${url}`)
  })
  const onClose = vi.fn()
  renderAdmin(
    <PromotionReviewBatchDialog
      selection={{ selection: 'ids', event_ids: [5, 6, 7, 8] }}
      count={4}
      action='confirm'
      onClose={onClose}
    />
  )
  await userEvent.type(
    screen.getByLabelText('Review reason'),
    'Verified receipt batch'
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Create batch preview' })
  )
  expect(await screen.findByText('Review snapshot')).toBeVisible()
  expect(screen.getByTitle('9007199254740994.125')).toHaveTextContent(
    '9007199254740994.125 quota units (exact)'
  )
  expect(post).toHaveBeenCalledWith(
    '/api/promotion-star/admin/review-batches/preview',
    {
      selection: 'ids',
      event_ids: [5, 6, 7, 8],
      action: 'confirm',
      reason: 'Verified receipt batch',
    },
    expect.objectContaining({ signal: expect.any(AbortSignal) })
  )
  expect(
    post.mock.calls.filter(([url]) => url.endsWith('/execute'))
  ).toHaveLength(0)
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Review batch execution' })
    ).toBeEnabled()
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Review batch execution' })
  )
  expect(await screen.findByRole('alertdialog')).toHaveTextContent(
    'frozen-review-snapshot'
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Verify and execute batch' })
  )
  await screen.findByLabelText('Authenticator code or backup code')
  expect(
    post.mock.calls.filter(([url]) => url.endsWith('/execute'))
  ).toHaveLength(0)
  await verify()
  expect(await screen.findByText('Review execution paused')).toBeVisible()
  expect(post).toHaveBeenCalledWith(
    '/api/verify',
    expect.objectContaining({
      scope,
      context: {
        batch_id: 41,
        snapshot_hash: 'frozen-review-snapshot',
        action: 'confirm',
        reason: 'Verified receipt batch',
      },
    }),
    expect.anything()
  )
  expect(post).toHaveBeenCalledWith(
    '/api/promotion-star/admin/review-batches/41/execute',
    {
      snapshot_hash: 'frozen-review-snapshot',
      action: 'confirm',
      reason: 'Verified receipt batch',
    },
    expect.objectContaining({
      headers: { 'X-Security-Proof': 'single-use-proof' },
      singleUseAuthorization: true,
    })
  )
  expect(
    await screen.findByRole('row', { name: /Succeeded Processing/ })
  ).toBeVisible()
  expect(
    screen.getByRole('row', { name: /Skipped.*Settlement is not confirmed/ })
  ).toBeVisible()
  expect(
    screen.getByRole('row', {
      name: /Failed.*The refund exceeds the original confirmed amount/,
    })
  ).toBeVisible()
  expect(screen.getByRole('row', { name: /Not attempted/ })).toBeVisible()
  expect(
    screen.getByText(
      'Successful confirmations queue commission processing. A pending event is not yet processed and no wallet payout is made.'
    )
  ).toBeVisible()
  expect(
    screen.queryByText('Review execution finished')
  ).not.toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: 'Resume with verification' })
  ).toBeEnabled()
  expect(
    post.mock.calls.filter(([url]) => url.endsWith('/execute'))
  ).toHaveLength(1)
  expect(onClose).not.toHaveBeenCalled()
})

it('a batch restored from the URL resumes its authorized frozen snapshot with fresh verification after preview expiry', async () => {
  const scope = 'admin.promotion_star.review_batch'
  const post = mockVerification(scope)
  const batch: PromotionReviewBatchPage = {
    batch: {
      id: 52,
      snapshot_hash: 'original-paused-snapshot',
      action: 'exclude',
      reason: 'Previously authorized receipt investigation',
      status: 'paused',
      expires_at_ms: 1,
      created_at_ms: 1795305600000,
      authorized_at_ms: 1795305601000,
      total: 2,
      eligible_count: 2,
      ineligible_count: 0,
      consumption_quota: '500000.25',
      refund_quota: '0',
      processed_count: 1,
      success_count: 1,
      skip_count: 0,
      fail_count: 0,
      remaining_count: 1,
    },
    items: [
      {
        id: 1,
        event_id: 8,
        event_key: 'frozen-private-event',
        original_event_key: '',
        user_id: 18,
        invitee_user_id: 21,
        kind: 'consumption',
        source: 'wallet_usage',
        state: 'review',
        quota: '500000.25',
        settled_at_ms: 1795305600000,
        updated_at_ms: 1795305600100,
        can_confirm: true,
        eligible: true,
        ineligible_reason: '',
        result: 'pending',
        result_code: '',
        result_state: '',
        processed_at_ms: 0,
      },
    ],
    total: 2,
    p: 1,
    page_size: 20,
  }
  let serverPage = batch
  const get = vi.mocked(api.get).mockImplementation(async (url) => {
    if (url === '/api/verify/methods') return verificationRequirements(scope)
    if (url === '/api/promotion-star/admin/review-events') {
      return {
        data: {
          success: true,
          data: { items: [], total: 0, p: 1, page_size: 20 },
        },
      }
    }
    if (url === '/api/promotion-star/admin/review-batches/52') {
      return { data: { success: true, data: serverPage } }
    }
    throw new Error(`Unexpected restored batch read: ${url}`)
  })
  post.mockImplementation(async (url) => {
    if (url === '/api/verify') {
      return {
        data: {
          success: true,
          data: {
            proof_token: 'fresh-resume-proof',
            scope,
            method: '2fa',
            expires_at: Math.floor(Date.now() / 1000) + 60,
          },
        },
      }
    }
    if (url === '/api/promotion-star/admin/review-batches/52/execute') {
      serverPage = {
        ...batch,
        batch: {
          ...batch.batch,
          status: 'completed',
          processed_count: 2,
          success_count: 2,
          remaining_count: 0,
        },
        items: batch.items.map((item) => ({
          ...item,
          result: 'success',
          result_code: 'applied',
          result_state: 'ignored',
        })),
      }
      return { data: { success: true, data: serverPage } }
    }
    throw new Error(`Unexpected restored batch write: ${url}`)
  })
  const first = await renderAdminPage('/promotion-star-admin?tab=review')
  await userEvent.type(await screen.findByLabelText('Review batch ID'), '52')
  await userEvent.click(
    screen.getByRole('button', { name: 'Open review batch' })
  )
  expect(await screen.findByText('Review execution paused')).toBeVisible()
  await waitFor(() =>
    expect(first.state.location.search).toEqual({
      tab: 'review',
      review_batch: 52,
    })
  )
  const savedUrl = first.state.location.href
  await userEvent.click(screen.getAllByRole('button', { name: 'Close' })[0])
  await waitFor(() =>
    expect(first.state.location.search).toEqual({ tab: 'review' })
  )
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  cleanup()
  client.clear()
  const restored = await renderAdminPage(savedUrl)
  expect(await screen.findByText('Review execution paused')).toBeVisible()
  expect(restored.state.location.search).toEqual({
    tab: 'review',
    review_batch: 52,
  })
  expect(
    screen.queryByText('This batch preview has expired. Create a new preview.')
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Create batch preview' })
  ).not.toBeInTheDocument()
  expect(
    get.mock.calls.filter(
      ([url]) => url === '/api/promotion-star/admin/review-batches/52'
    )
  ).toHaveLength(2)
  expect(post).not.toHaveBeenCalled()
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Resume with verification' })
    ).toBeEnabled()
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Resume with verification' })
  )
  expect(await screen.findByRole('alertdialog')).toHaveTextContent(
    'original-paused-snapshot'
  )
  expect(screen.getByRole('alertdialog')).toHaveTextContent(
    'Previously authorized receipt investigation'
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Verify and execute batch' })
  )
  await screen.findByLabelText('Authenticator code or backup code')
  expect(
    post.mock.calls.filter(([url]) => url.endsWith('/execute'))
  ).toHaveLength(0)
  await verify()
  expect(await screen.findByText('Review execution finished')).toBeVisible()
  expect(post).toHaveBeenCalledWith(
    '/api/verify',
    expect.objectContaining({
      scope,
      context: {
        batch_id: 52,
        snapshot_hash: 'original-paused-snapshot',
        action: 'exclude',
        reason: 'Previously authorized receipt investigation',
      },
    }),
    expect.anything()
  )
  expect(post).toHaveBeenCalledWith(
    '/api/promotion-star/admin/review-batches/52/execute',
    {
      snapshot_hash: 'original-paused-snapshot',
      action: 'exclude',
      reason: 'Previously authorized receipt investigation',
    },
    expect.objectContaining({
      headers: { 'X-Security-Proof': 'fresh-resume-proof' },
      singleUseAuthorization: true,
    })
  )
  expect(
    post.mock.calls.filter(([url]) => url.endsWith('/execute'))
  ).toHaveLength(1)
  expect(post.mock.calls.some(([url]) => url.endsWith('/preview'))).toBe(false)
})

it('automatic review remains a pending switch until verification binds the target, state and policy version', async () => {
  const scope = 'admin.promotion_star.auto_review'
  const post = mockVerification(scope)
  const policy: PromotionAutoReviewPolicy = {
    user_id: 18,
    enabled: false,
    version: 7,
    effective_at_ms: 0,
    operator_id: 1,
    reason: 'Previously disabled',
    updated_at_ms: 1795305600000,
  }
  vi.mocked(api.get).mockImplementation(async (url) => {
    if (url === '/api/verify/methods') return verificationRequirements(scope)
    if (url === '/api/promotion-star/admin/profiles/18/auto-review') {
      return { data: { success: true, data: policy } }
    }
    throw new Error(`Unexpected policy read: ${url}`)
  })
  const patch = vi.spyOn(api, 'patch').mockResolvedValue({
    data: { success: true, data: { ...policy, enabled: true, version: 8 } },
  })
  const onClose = vi.fn()
  renderAdmin(
    <PromotionAutoReviewDialog
      profile={{
        ...profile,
        username: 'partner',
        display_name: 'Partner',
        user_deleted: false,
      }}
      onClose={onClose}
    />
  )
  const toggle = await screen.findByRole('switch', {
    name: 'Enable automatic review',
  })
  expect(toggle).not.toBeChecked()
  expect(screen.getByRole('button', { name: 'Review change' })).toBeDisabled()
  await userEvent.click(toggle)
  expect(toggle).toBeChecked()
  expect(patch).not.toHaveBeenCalled()
  expect(
    screen.getByText(
      'Applies only to new events created after enabling. Historical records still require manual review.'
    )
  ).toBeVisible()
  await userEvent.type(
    screen.getByLabelText('Review reason'),
    'Enable verified wallet receipts only'
  )
  await userEvent.click(screen.getByRole('button', { name: 'Review change' }))
  expect(await screen.findByRole('alertdialog')).toHaveTextContent('Enabled')
  expect(screen.getByRole('alertdialog')).toHaveTextContent('7')
  await userEvent.click(screen.getByRole('button', { name: 'Verify and save' }))
  await screen.findByLabelText('Authenticator code or backup code')
  expect(patch).not.toHaveBeenCalled()
  await userEvent.keyboard('{Escape}')
  expect(await screen.findByRole('alertdialog')).toHaveTextContent('Enabled')
  expect(patch).not.toHaveBeenCalled()
  expect(post.mock.calls.filter(([url]) => url === '/api/verify')).toHaveLength(
    0
  )
  await userEvent.click(screen.getByRole('button', { name: 'Verify and save' }))
  await screen.findByLabelText('Authenticator code or backup code')
  await verify()
  await waitFor(() => expect(onClose).toHaveBeenCalled())
  const payload = {
    enabled: true,
    expected_version: 7,
    reason: 'Enable verified wallet receipts only',
  }
  expect(post).toHaveBeenCalledWith(
    '/api/verify',
    expect.objectContaining({ scope, context: { user_id: 18, ...payload } }),
    expect.anything()
  )
  expect(patch).toHaveBeenCalledWith(
    '/api/promotion-star/admin/profiles/18/auto-review',
    payload,
    expect.objectContaining({
      headers: { 'X-Security-Proof': 'single-use-proof' },
      singleUseAuthorization: true,
    })
  )
})

it('a suspended profile cannot enable automatic review but can verify disabling an existing policy', async () => {
  const scope = 'admin.promotion_star.auto_review'
  mockVerification(scope)
  let enabled = false
  vi.mocked(api.get).mockImplementation(async (url) => {
    if (url === '/api/verify/methods') return verificationRequirements(scope)
    if (url === '/api/promotion-star/admin/profiles/18/auto-review') {
      return {
        data: {
          success: true,
          data: {
            user_id: 18,
            enabled,
            version: 4,
            effective_at_ms: 0,
            operator_id: 1,
            reason: '',
            updated_at_ms: 0,
          },
        },
      }
    }
    throw new Error(`Unexpected policy read: ${url}`)
  })
  const patch = vi
    .spyOn(api, 'patch')
    .mockResolvedValue({ data: { success: true } })
  const suspended = {
    ...profile,
    status: 'suspended' as const,
    username: 'partner',
    display_name: 'Partner',
    user_deleted: false,
  }
  const first = renderAdmin(
    <PromotionAutoReviewDialog profile={suspended} onClose={vi.fn()} />
  )
  const disabledToggle = await screen.findByRole('switch', {
    name: 'Enable automatic review',
  })
  expect(disabledToggle).toHaveAttribute('aria-disabled', 'true')
  await userEvent.click(disabledToggle)
  expect(disabledToggle).not.toBeChecked()
  expect(screen.getByRole('button', { name: 'Review change' })).toBeDisabled()
  expect(patch).not.toHaveBeenCalled()
  first.unmount()
  client.clear()
  enabled = true
  const onClose = vi.fn()
  renderAdmin(
    <PromotionAutoReviewDialog profile={suspended} onClose={onClose} />
  )
  const toggle = await screen.findByRole('switch', {
    name: 'Enable automatic review',
  })
  expect(toggle).toBeChecked()
  expect(toggle).not.toHaveAttribute('aria-disabled', 'true')
  await userEvent.click(toggle)
  expect(toggle).not.toBeChecked()
  expect(toggle).toHaveAttribute('aria-disabled', 'true')
  await userEvent.type(
    screen.getByLabelText('Review reason'),
    'Disable policy for suspended partner'
  )
  await userEvent.click(screen.getByRole('button', { name: 'Review change' }))
  await userEvent.click(
    await screen.findByRole('button', { name: 'Verify and save' })
  )
  await verify()
  await waitFor(() => expect(onClose).toHaveBeenCalled())
  expect(patch).toHaveBeenCalledWith(
    '/api/promotion-star/admin/profiles/18/auto-review',
    {
      enabled: false,
      expected_version: 4,
      reason: 'Disable policy for suspended partner',
    },
    expect.objectContaining({ singleUseAuthorization: true })
  )
})

it('invalid rates cannot proceed to confirmation and zero is accepted as a valid rate', async () => {
  const get = vi.spyOn(api, 'get')
  renderAdmin(<PromotionAdminDialog action='grant' onClose={vi.fn()} />)
  await userEvent.type(screen.getByLabelText('User ID'), '18')
  await userEvent.type(screen.getByLabelText('Commission rate (%)'), '100.01')
  await userEvent.type(screen.getByLabelText('Public reason'), 'Initial grant')
  await userEvent.click(screen.getByRole('button', { name: 'Review change' }))
  expect(
    await screen.findByText(
      'Enter a rate from 0 to 100 with at most two decimal places'
    )
  ).toBeVisible()
  expect(screen.getByLabelText('Commission rate (%)')).toHaveAttribute(
    'aria-invalid',
    'true'
  )
  expect(get).not.toHaveBeenCalled()
  await userEvent.clear(screen.getByLabelText('Commission rate (%)'))
  await userEvent.type(screen.getByLabelText('Commission rate (%)'), '0')
  await userEvent.click(screen.getByRole('button', { name: 'Review change' }))
  expect(await screen.findByRole('alertdialog')).toHaveTextContent('0%')
})

it('rate changes verify the exact target, basis points and reason before sending a nonreplayable PATCH', async () => {
  const post = mockVerification('admin.promotion_star.rate')
  const patch = vi
    .spyOn(api, 'patch')
    .mockResolvedValue({ data: { success: true } })
  const onClose = vi.fn()
  renderAdmin(
    <PromotionAdminDialog action='rate' profile={profile} onClose={onClose} />
  )
  await userEvent.clear(screen.getByLabelText('Commission rate (%)'))
  await userEvent.type(screen.getByLabelText('Commission rate (%)'), '12.34')
  await userEvent.type(
    screen.getByLabelText('Public reason'),
    'Prospective rate change'
  )
  await userEvent.click(screen.getByRole('button', { name: 'Review change' }))
  await userEvent.click(
    await screen.findByRole('button', { name: 'Verify and save' })
  )
  await screen.findByLabelText('Authenticator code or backup code')
  expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  expect(patch).not.toHaveBeenCalled()
  await verify()
  await waitFor(() => expect(onClose).toHaveBeenCalled())
  expect(post).toHaveBeenCalledWith(
    '/api/verify',
    expect.objectContaining({
      scope: 'admin.promotion_star.rate',
      context: {
        user_id: 18,
        rate_bps: 1234,
        reason: 'Prospective rate change',
      },
    }),
    expect.anything()
  )
  expect(patch).toHaveBeenCalledWith(
    '/api/promotion-star/admin/profiles/18/rate',
    { rate_bps: 1234, reason: 'Prospective rate change' },
    expect.objectContaining({
      headers: { 'X-Security-Proof': 'single-use-proof' },
      singleUseAuthorization: true,
    })
  )
})

it('expired proof leaves the confirmation available for a new verification without revoking admin access', async () => {
  const post = mockVerification('admin.promotion_star.rate')
  const patch = vi
    .spyOn(api, 'patch')
    .mockRejectedValueOnce(
      new AxiosError('Expired', undefined, undefined, undefined, {
        status: 403,
        data: { code: 'SECURITY_PROOF_EXPIRED' },
      } as AxiosResponse)
    )
    .mockResolvedValue({ data: { success: true } })
  const onClose = vi.fn()
  renderAdmin(
    <PromotionAdminDialog action='rate' profile={profile} onClose={onClose} />
  )
  await userEvent.type(
    screen.getByLabelText('Public reason'),
    'Retry rate change'
  )
  await userEvent.click(screen.getByRole('button', { name: 'Review change' }))
  await userEvent.click(
    await screen.findByRole('button', { name: 'Verify and save' })
  )
  await verify()
  await waitFor(() => expect(patch).toHaveBeenCalledTimes(1))
  expect(await screen.findByRole('alertdialog')).toBeVisible()
  expect(
    screen.queryByText('Promotion Star access is unavailable')
  ).not.toBeInTheDocument()
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Verify and save' })
    ).toBeEnabled()
  )
  await userEvent.click(screen.getByRole('button', { name: 'Verify and save' }))
  await verify()
  await waitFor(() => expect(onClose).toHaveBeenCalled())
  expect(post.mock.calls.filter(([url]) => url === '/api/verify')).toHaveLength(
    2
  )
  expect(patch).toHaveBeenCalledTimes(2)
})

it('cancelling security verification returns to confirmation without changing access', async () => {
  const post = mockVerification('admin.promotion_star.suspend')
  renderAdmin(
    <PromotionAdminDialog
      action='suspend'
      profile={profile}
      onClose={vi.fn()}
    />
  )
  await userEvent.type(
    screen.getByLabelText('Public reason'),
    'Paused partnership'
  )
  await userEvent.click(screen.getByRole('button', { name: 'Review change' }))
  await userEvent.click(
    await screen.findByRole('button', { name: 'Verify and save' })
  )
  await screen.findByLabelText('Authenticator code or backup code')
  await userEvent.keyboard('{Escape}')
  expect(await screen.findByRole('alertdialog')).toBeVisible()
  expect(post).not.toHaveBeenCalled()
})

it('a signed adjustment preserves exact decimals and binds private evidence and idempotency in the proof', async () => {
  const post = mockVerification('admin.promotion_star.adjust')
  renderAdmin(
    <PromotionAdminDialog action='adjust' profile={profile} onClose={vi.fn()} />
  )
  await userEvent.type(
    screen.getByLabelText('Signed commission amount (quota units)'),
    '-12500.0001'
  )
  await userEvent.type(
    screen.getByLabelText('Public reason'),
    'Duplicate commission correction'
  )
  await userEvent.type(
    screen.getByLabelText('Private evidence'),
    'Internal reconciliation note'
  )
  const key = (screen.getByLabelText('Idempotency key') as HTMLInputElement)
    .value
  await userEvent.click(screen.getByRole('button', { name: 'Review change' }))
  expect(await screen.findByRole('alertdialog')).toHaveTextContent(
    '-12500.0001'
  )
  await userEvent.click(screen.getByRole('button', { name: 'Verify and save' }))
  await verify()
  const payload = {
    commission_quota: '-12500.0001',
    reason: 'Duplicate commission correction',
    evidence: 'Internal reconciliation note',
    idempotency_key: key,
  }
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/promotion-star/admin/profiles/18/adjustments',
      payload,
      expect.objectContaining({ singleUseAuthorization: true })
    )
  )
  expect(post).toHaveBeenCalledWith(
    '/api/verify',
    expect.objectContaining({ context: { user_id: 18, ...payload } }),
    expect.anything()
  )
})

it('an actor change during verification prevents the old administrator operation', async () => {
  const post = mockVerification('admin.promotion_star.suspend')
  renderAdmin(
    <PromotionAdminDialog
      action='suspend'
      profile={profile}
      onClose={vi.fn()}
    />
  )
  await userEvent.type(screen.getByLabelText('Public reason'), 'Pause')
  await userEvent.click(screen.getByRole('button', { name: 'Review change' }))
  await userEvent.click(
    await screen.findByRole('button', { name: 'Verify and save' })
  )
  await screen.findByLabelText('Authenticator code or backup code')
  act(() => {
    useAuthStore.getState().auth.setUser({
      id: 4,
      username: 'new-user',
      role: 1,
      promotion_star_enabled: true,
    })
  })
  expect(
    await screen.findByText('Promotion Star access is unavailable')
  ).toBeVisible()
  expect(
    screen.queryByLabelText('Authenticator code or backup code')
  ).not.toBeInTheDocument()
  expect(post).not.toHaveBeenCalled()
})

it('unreliable review amounts and provisional settlements cannot be confirmed', async () => {
  const entries: PromotionReviewEvent[] = [
    {
      id: 1,
      event_key: 'private-event-a',
      user_id: 18,
      invitee_user_id: 21,
      source: 'wallet_usage',
      state: 'review',
      quota: '500000',
      settled_at_ms: 1795305600000,
      updated_at_ms: 1795305600100,
      review_reason: 'Unreliable amount',
      can_confirm: false,
    },
    {
      id: 2,
      event_key: 'private-event-b',
      user_id: 18,
      invitee_user_id: 22,
      source: 'wallet_usage',
      state: 'provisional',
      quota: '0',
      settled_at_ms: 0,
      updated_at_ms: 1795305600100,
      review_reason: 'Awaiting provider',
    },
  ]
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: { items: entries, total: 2, p: 1, page_size: 20 },
    },
  })
  renderAdmin(<PromotionReview />)
  const row = await screen.findByRole('row', { name: /Unreliable amount/ })
  expect(
    within(row).getByRole('button', { name: 'Confirm reconciliation' })
  ).toBeDisabled()
  expect(
    within(row).getByRole('button', { name: 'Exclude from commission' })
  ).toBeEnabled()
  const provisional = screen.getByRole('row', { name: /Awaiting provider/ })
  expect(within(provisional).queryByRole('button')).not.toBeInTheDocument()
  expect(screen.queryByText('private-event-a')).not.toBeInTheDocument()
})

it('review confirmation binds the immutable economic snapshot in proof and mutation payload', async () => {
  const scope = 'admin.promotion_star.review'
  const post = mockVerification(scope)
  vi.mocked(api.get).mockImplementation(async (url) => {
    if (url === '/api/verify/methods') return verificationRequirements(scope)
    return {
      data: {
        success: true,
        data: {
          items: [
            {
              id: 5,
              event_key: 'private-event-key',
              user_id: 18,
              invitee_user_id: 21,
              source: 'wallet_usage',
              state: 'review',
              quota: '500000.25',
              settled_at_ms: 1795305600000,
              updated_at_ms: 1795305600100,
              review_reason: 'Ready for review',
              can_confirm: true,
            },
          ],
          total: 1,
          p: 1,
          page_size: 20,
        },
      },
    }
  })
  renderAdmin(<PromotionReview />)
  await userEvent.click(
    await screen.findByRole('button', { name: 'Confirm reconciliation' })
  )
  await userEvent.type(
    screen.getByLabelText('Review reason'),
    'Verified settlement'
  )
  await userEvent.click(screen.getByRole('button', { name: 'Verify and save' }))
  await verify()
  const payload = {
    state: 'pending',
    reason: 'Verified settlement',
    expected_updated_at_ms: 1795305600100,
    expected_quota: '500000.25',
    expected_settled_at_ms: 1795305600000,
  }
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/promotion-star/admin/review-events/5/resolve',
      payload,
      expect.objectContaining({ singleUseAuthorization: true })
    )
  )
  expect(post).toHaveBeenCalledWith(
    '/api/verify',
    expect.objectContaining({
      scope,
      context: { event_key: 'private-event-key', ...payload },
    }),
    expect.anything()
  )
})
