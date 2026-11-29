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
import { PromotionStarView } from '../admin-view'
import { getPromotionReviewBatch } from '../api'
import { PromotionAccess } from '../components/promotion-access'
import {
  PromotionInvitees,
  PromotionLedger,
} from '../components/promotion-records'
import { PromotionReview } from '../components/promotion-review'
import { PromotionReviewBatchDialog } from '../components/promotion-review-batch-dialog'
import { PromotionSummary } from '../components/promotion-summary'
import { canViewPromotion, requirePromotionAccess } from '../lib/access'
import {
  promotionAdminViewSearch,
  promotionManagementSearch,
} from '../lib/admin-view'
import type {
  PromotionAdminProfile,
  PromotionOverview,
  PromotionReviewBatchPage,
} from '../types'

const filters = { start_date: '2026-11-01', end_date: '2026-11-22' }
const totals = {
  wallet_consumption: '1500000',
  wallet_refund: '500000',
  wallet_net: '1000000',
  commission: '100000',
  adjustment: '-25000',
  commission_net: '75000',
}
const profile = {
  user_id: 7,
  status: 'active' as const,
  rate_bps: 1250,
  created_at_ms: 1,
  updated_at_ms: 1,
  first_activated_at_ms: 1,
  current_rule_id: 3,
}
const adminProfile: PromotionAdminProfile = {
  ...profile,
  username: 'target-seven',
  display_name: 'Target Seven',
  user_deleted: false,
}
let client: QueryClient

async function renderPromotionView(path: string) {
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const management = createRoute({
    getParentRoute: () => auth,
    path: '/promotion-star-admin/',
    validateSearch: promotionManagementSearch,
  })
  const page = createRoute({
    getParentRoute: () => auth,
    path: '/promotion-star-admin/$userId',
    validateSearch: promotionAdminViewSearch,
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
        page.update({
          component: function PromotionViewRoute() {
            const params = page.useParams()
            const search = page.useSearch()
            const navigate = page.useNavigate()
            return (
              <PromotionStarView
                userId={Number(params.userId)}
                search={search}
                onSearchChange={(next) => void navigate({ search: next })}
              />
            )
          },
        }),
      ]),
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

function renderFeature(
  children: React.ReactNode,
  scope: 'self' | 'admin' = 'self'
) {
  return render(
    <QueryClientProvider client={client}>
      <PromotionAccess scope={scope}>{children}</PromotionAccess>
    </QueryClientProvider>
  )
}

function batchAccessError(status: number, data: object): AxiosError {
  return new AxiosError('Access denied', undefined, undefined, undefined, {
    status,
    data: {
      success: false,
      message: 'Unauthorized, insufficient privileges',
      ...data,
    },
  } as AxiosResponse)
}

function batchPage(id: number): PromotionReviewBatchPage {
  return {
    batch: {
      id,
      snapshot_hash: `private-snapshot-${id}`,
      action: 'confirm',
      reason: `Private batch ${id} receipt evidence`,
      status: 'preview',
      expires_at_ms: Date.now() + 600000,
      created_at_ms: 1795305600000,
      authorized_at_ms: 0,
      total: 1,
      eligible_count: 1,
      ineligible_count: 0,
      consumption_quota: '123456789.125',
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

beforeEach(() => {
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  useAuthStore.getState().auth.setUser({
    id: 7,
    username: 'promoter',
    role: 1,
    promotion_star_enabled: true,
  })
})
afterEach(() => {
  cleanup()
  client.clear()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

it('a personal promotion capability never grants admin access and missing capabilities fail closed', () => {
  const promoter = useAuthStore.getState().auth.user
  expect(canViewPromotion(promoter, 'self')).toBe(true)
  expect(canViewPromotion(promoter, 'admin')).toBe(false)
  expect(() => requirePromotionAccess('admin')).toThrow()
  expect(
    canViewPromotion({ id: 8, username: 'admin', role: 100 }, 'self')
  ).toBe(false)
  useAuthStore.getState().auth.setUser({ id: 8, username: 'legacy', role: 1 })
  const get = vi.spyOn(api, 'get')
  renderFeature(<PromotionInvitees filters={filters} />)
  expect(screen.getByText('Promotion Star access is unavailable')).toBeVisible()
  expect(get).not.toHaveBeenCalled()
  expect(() => requirePromotionAccess('self')).toThrow()
})

it('invitee rows show only safe identity and totals even if the response carries private fields', async () => {
  const get = vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        items: [
          {
            user_id: 18,
            display_name: 'A long but safe direct invitee name',
            ...totals,
            email: 'secret@example.com',
            ip: '10.1.2.3',
            key: 'secret-api-key',
            request_id: 'hidden-request',
            model: 'hidden-model',
            channel: 'hidden-channel',
          },
        ],
        total: 1,
        p: 1,
        page_size: 20,
      },
    },
  })
  renderFeature(<PromotionInvitees filters={filters} />)
  expect(
    await screen.findByText('A long but safe direct invitee name')
  ).toBeVisible()
  expect(screen.getByRole('columnheader', { name: 'User ID' })).toBeVisible()
  expect(
    screen.getByRole('columnheader', { name: 'Net wallet consumption' })
  ).toBeVisible()
  for (const secret of [
    'secret@example.com',
    '10.1.2.3',
    'secret-api-key',
    'hidden-request',
    'hidden-model',
    'hidden-channel',
  ]) {
    expect(screen.queryByText(secret)).not.toBeInTheDocument()
  }
  expect(get).toHaveBeenCalledWith(
    '/api/promotion-star/invitees',
    expect.objectContaining({
      params: { ...filters, p: 1, page_size: 20 },
      disableDuplicate: true,
      signal: expect.any(AbortSignal),
    })
  )
})

it('revoking capability removes visible rows and cached data before another response can render', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        items: [{ user_id: 18, display_name: 'Revoked invitee', ...totals }],
        total: 1,
        p: 1,
        page_size: 20,
      },
    },
  })
  renderFeature(<PromotionInvitees filters={filters} />)
  await screen.findByText('Revoked invitee')
  act(() => {
    useAuthStore.getState().auth.setUser({
      id: 7,
      username: 'promoter',
      role: 1,
      promotion_star_enabled: false,
    })
  })
  expect(screen.queryByText('Revoked invitee')).not.toBeInTheDocument()
  expect(screen.getByText('Promotion Star access is unavailable')).toBeVisible()
  await waitFor(() =>
    expect(
      client
        .getQueryCache()
        .findAll({ queryKey: ['promotion-star', 7, 'self'] })
    ).toHaveLength(0)
  )
})

it('switching actor cancels the former request and never displays its late result', async () => {
  let resolveFirst!: (value: { data: object }) => void
  const first = new Promise<{ data: object }>((resolve) => {
    resolveFirst = resolve
  })
  const get = vi
    .spyOn(api, 'get')
    .mockReturnValueOnce(first)
    .mockResolvedValue({
      data: {
        success: true,
        data: {
          items: [
            { user_id: 19, display_name: 'New actor invitee', ...totals },
          ],
          total: 1,
          p: 1,
          page_size: 20,
        },
      },
    })
  renderFeature(<PromotionInvitees filters={filters} />)
  await waitFor(() => expect(get).toHaveBeenCalledTimes(1))
  const signal = get.mock.calls[0][1]?.signal
  act(() => {
    useAuthStore.getState().auth.setUser({
      id: 9,
      username: 'new-promoter',
      role: 1,
      promotion_star_enabled: true,
    })
  })
  await screen.findByText('New actor invitee')
  await act(async () =>
    resolveFirst({
      data: {
        success: true,
        data: {
          items: [
            { user_id: 18, display_name: 'Old private invitee', ...totals },
          ],
          total: 1,
        },
      },
    })
  )
  expect(signal?.aborted).toBe(true)
  expect(screen.queryByText('Old private invitee')).not.toBeInTheDocument()
  expect(
    client.getQueryCache().findAll({ queryKey: ['promotion-star', 7] })
  ).toHaveLength(0)
})

it('a revoked self API response clears cached summaries and removes the capability', async () => {
  vi.spyOn(api, 'get').mockRejectedValue(
    new AxiosError('forbidden', undefined, undefined, undefined, {
      status: 403,
      data: { code: 'PROMOTION_STAR_FORBIDDEN' },
    } as AxiosResponse)
  )
  renderFeature(<PromotionInvitees filters={filters} />)
  expect(
    await screen.findByText('Promotion Star access is unavailable')
  ).toBeVisible()
  expect(useAuthStore.getState().auth.user?.promotion_star_enabled).toBe(false)
  expect(
    client.getQueryCache().findAll({ queryKey: ['promotion-star', 7] })
  ).toHaveLength(0)
})

it('an exact batch-object denial erases every sensitive page, preserves retry and leaves other management access usable', async () => {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'admin', role: 100 })
  const batchPrefix = ['promotion-star', 1, 'admin', 'review-batch', 52]
  const activeKey = [...batchPrefix, { p: 1, page_size: 20 }]
  client.setQueryData(activeKey, batchPage(52))
  client.setQueryData([...batchPrefix, { p: 2, page_size: 20 }], batchPage(52))
  client.setQueryData([...batchPrefix, { p: 1, page_size: 50 }], batchPage(52))
  const otherBatchKey = [
    'promotion-star',
    1,
    'admin',
    'review-batch',
    41,
    { p: 1, page_size: 20 },
  ]
  const otherActorKey = [
    'promotion-star',
    2,
    'admin',
    'review-batch',
    52,
    { p: 1, page_size: 20 },
  ]
  const selfKey = ['promotion-star', 1, 'self', 'overview']
  const otherBatch = batchPage(41)
  const otherActorBatch = batchPage(52)
  client.setQueryData(otherBatchKey, otherBatch)
  client.setQueryData(otherActorKey, otherActorBatch)
  client.setQueryData(selfKey, { permitted: true })
  let rejectActive!: (error: unknown) => void
  const activeRead = new Promise<never>((_, reject) => {
    rejectActive = reject
  })
  let resolveOtherPage!: (response: { data: object }) => void
  const otherRead = new Promise<{ data: object }>((resolve) => {
    resolveOtherPage = resolve
  })
  let first = true
  let permitted = false
  const get = vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    if (url === '/api/promotion-star/admin/review-batches/52') {
      const params: { p?: number } = config?.params ?? {}
      if (params.p === 3) return otherRead
      if (first) {
        first = false
        return activeRead
      }
      if (!permitted) {
        throw batchAccessError(403, {
          code: 'PROMOTION_STAR_BATCH_ACCESS_DENIED',
        })
      }
      return { data: { success: true, data: batchPage(52) } }
    }
    if (url === '/api/promotion-star/admin/review-batches/41') {
      return { data: { success: true, data: batchPage(41) } }
    }
    return {
      data: {
        success: true,
        data: { items: [], total: 0, p: 1, page_size: 20 },
      },
    }
  })
  await renderPromotionView('/promotion-star-admin?tab=review&review_batch=52')
  await screen.findByText('Private batch 52 receipt evidence')
  const otherPage = client
    .fetchQuery({
      queryKey: [...batchPrefix, { p: 3, page_size: 20 }],
      queryFn: ({ signal }) =>
        getPromotionReviewBatch(52, { p: 3, page_size: 20 }, signal),
    })
    .catch((error: unknown) => error)
  await waitFor(() =>
    expect(get).toHaveBeenCalledWith(
      '/api/promotion-star/admin/review-batches/52',
      expect.objectContaining({ params: { p: 3, page_size: 20 } })
    )
  )
  const otherSignal = get.mock.calls.find(([, config]) => {
    const params: { p?: number } = config?.params ?? {}
    return params.p === 3
  })?.[1]?.signal
  await act(async () =>
    rejectActive(
      batchAccessError(403, { code: 'PROMOTION_STAR_BATCH_ACCESS_DENIED' })
    )
  )
  expect(
    await screen.findByText('Failed to load Promotion Star data')
  ).toBeVisible()
  expect(
    screen.queryByText('Promotion Star access is unavailable')
  ).not.toBeInTheDocument()
  expect(
    screen.queryByText('Private batch 52 receipt evidence')
  ).not.toBeInTheDocument()
  expect(screen.queryByText('Batch 52')).not.toBeInTheDocument()
  expect(
    screen.queryByText('Selected consumption basis')
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('dialog', { name: 'Bulk reconciliation confirmation' })
  ).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled()
  expect(client.getQueryState(activeKey)?.status).toBe('error')
  expect(
    client
      .getQueryCache()
      .findAll({ queryKey: batchPrefix })
      .every((query) => query.state.data === undefined)
  ).toBe(true)
  expect(otherSignal?.aborted).toBe(true)
  expect(client.getQueryData(otherBatchKey)).toEqual(otherBatch)
  expect(client.getQueryData(otherActorKey)).toEqual(otherActorBatch)
  expect(client.getQueryData(selfKey)).toEqual({ permitted: true })
  await act(async () =>
    resolveOtherPage({ data: { success: true, data: batchPage(52) } })
  )
  await otherPage
  expect(
    client
      .getQueryCache()
      .findAll({ queryKey: batchPrefix })
      .every((query) => query.state.data === undefined)
  ).toBe(true)
  await userEvent.click(screen.getAllByRole('button', { name: 'Close' })[0])
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  expect(screen.getByRole('tab', { name: 'Reconciliation' })).toBeVisible()
  expect(screen.getByLabelText('Original record ID')).toBeVisible()
  await userEvent.type(screen.getByLabelText('Review batch ID'), '41')
  await userEvent.click(
    screen.getByRole('button', { name: 'Open review batch' })
  )
  expect(await screen.findByText('Batch 41')).toBeVisible()
  await userEvent.click(screen.getAllByRole('button', { name: 'Close' })[0])
  await userEvent.clear(screen.getByLabelText('Review batch ID'))
  await userEvent.type(screen.getByLabelText('Review batch ID'), '52')
  await userEvent.click(
    screen.getByRole('button', { name: 'Open review batch' })
  )
  expect(
    await screen.findByText('Failed to load Promotion Star data')
  ).toBeVisible()
  permitted = true
  await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
  expect(await screen.findByText('Batch 52')).toBeVisible()
  await userEvent.click(screen.getAllByRole('button', { name: 'Close' })[0])
  await userEvent.click(screen.getByRole('tab', { name: 'Promotion profiles' }))
  expect(
    await screen.findByRole('button', { name: 'Grant Promotion Star' })
  ).toBeVisible()
})

it('a standalone created batch discards its local snapshot fallback when the server denies that batch', async () => {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'admin', role: 100 })
  let rejectBatch!: (error: unknown) => void
  const pending = new Promise<never>((_, reject) => {
    rejectBatch = reject
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url.endsWith('/review-batches/52')) return pending
    return {
      data: {
        success: true,
        data: {
          items: [
            {
              id: 5,
              event_key: 'request:receipt',
              user_id: 18,
              invitee_user_id: 21,
              source: 'wallet_usage',
              state: 'review',
              quota: '500000',
              settled_at_ms: 1795305600000,
              updated_at_ms: 1795305600100,
              can_confirm: true,
              review_reason: 'Funding requires reconciliation',
            },
          ],
          total: 1,
          p: 1,
          page_size: 20,
        },
      },
    }
  })
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: batchPage(52) },
  })
  const view = renderFeature(
    <PromotionReviewBatchDialog
      selection={{ selection: 'ids', event_ids: [5] }}
      count={1}
      action='confirm'
      onClose={vi.fn()}
    />,
    'admin'
  )
  await userEvent.type(
    screen.getByLabelText('Review reason'),
    'Receipt evidence'
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Create batch preview' })
  )
  await screen.findByText('Batch 52')
  await act(async () =>
    rejectBatch(
      batchAccessError(403, { code: 'PROMOTION_STAR_BATCH_ACCESS_DENIED' })
    )
  )
  expect(
    await screen.findByText('Failed to load Promotion Star data')
  ).toBeVisible()
  expect(
    screen.queryByText('Private batch 52 receipt evidence')
  ).not.toBeInTheDocument()
  expect(screen.queryByText('Batch 52')).not.toBeInTheDocument()
  expect(
    screen.queryByText('Selected consumption basis')
  ).not.toBeInTheDocument()
  expect(
    screen.queryByText('Promotion Star access is unavailable')
  ).not.toBeInTheDocument()
  act(() => {
    void client.refetchQueries({
      queryKey: ['promotion-star', 1, 'admin', 'review-batch', 52],
    })
  })
  expect(
    screen.queryByText('Private batch 52 receipt evidence')
  ).not.toBeInTheDocument()
  expect(screen.queryByText('Batch 52')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Create batch preview' })
  ).not.toBeInTheDocument()
  view.unmount()
})

it.each([
  {
    label: 'role revocation',
    status: 403,
    data: { code: 'PROMOTION_STAR_FORBIDDEN' },
  },
  {
    label: 'middleware role revocation',
    status: 403,
    data: { code: 'AUTH_INSUFFICIENT_PRIVILEGE' },
  },
  {
    label: 'unknown denial',
    status: 403,
    data: { code: 'UNRECOGNIZED_FORBIDDEN' },
  },
  { label: 'message-only denial', status: 403, data: {} },
  {
    label: 'a nested code rather than the top-level contract',
    status: 403,
    data: { error: { code: 'PROMOTION_STAR_BATCH_ACCESS_DENIED' } },
  },
  {
    label: 'final session failure',
    status: 401,
    data: { code: 'AUTH_SESSION_INVALID' },
  },
  {
    label: 'an object code with the wrong HTTP status',
    status: 401,
    data: { code: 'PROMOTION_STAR_BATCH_ACCESS_DENIED' },
  },
])(
  'batch detail fails closed on $label and late data cannot restore actor-scope caches',
  async ({ status, data }) => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 1, username: 'admin', role: 100 })
    client.setQueryData(
      [
        'promotion-star',
        1,
        'admin',
        'review-batch',
        52,
        { p: 2, page_size: 20 },
      ],
      batchPage(52)
    )
    client.setQueryData(
      ['promotion-star', 1, 'admin', 'profile', 7],
      adminProfile
    )
    let resolveEvents!: (response: { data: object }) => void
    const pending = new Promise<{ data: object }>((resolve) => {
      resolveEvents = resolve
    })
    const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
      if (url.endsWith('/review-events')) return pending
      throw batchAccessError(status, data)
    })
    await renderPromotionView(
      '/promotion-star-admin?tab=review&review_batch=52'
    )
    expect(
      await screen.findByText('Promotion Star access is unavailable')
    ).toBeVisible()
    expect(screen.queryByRole('tab')).not.toBeInTheDocument()
    expect(
      screen.queryByLabelText('Original record ID')
    ).not.toBeInTheDocument()
    const signal = get.mock.calls.find(([url]) =>
      url.endsWith('/review-events')
    )?.[1]?.signal
    await act(async () =>
      resolveEvents({
        data: {
          success: true,
          data: { items: [], total: 0, p: 1, page_size: 20 },
        },
      })
    )
    expect(signal?.aborted).toBe(true)
    expect(
      client
        .getQueryCache()
        .findAll({ queryKey: ['promotion-star', 1, 'admin'] })
    ).toHaveLength(0)
  }
)

it('a batch-object denial during verification cancels the proof and does not replay execution', async () => {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'admin', role: 100 })
  const scope = 'admin.promotion_star.review_batch'
  let denyBatch = false
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/verify/methods') {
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
    if (url.endsWith('/review-batches/52')) {
      if (denyBatch) {
        throw batchAccessError(403, {
          code: 'PROMOTION_STAR_BATCH_ACCESS_DENIED',
        })
      }
      return { data: { success: true, data: batchPage(52) } }
    }
    return {
      data: {
        success: true,
        data: { items: [], total: 0, p: 1, page_size: 20 },
      },
    }
  })
  let resolveProof!: (response: { data: object }) => void
  const pending = new Promise<{ data: object }>((resolve) => {
    resolveProof = resolve
  })
  const post = vi.spyOn(api, 'post').mockReturnValue(pending)
  renderFeature(<PromotionReview batchId={52} />, 'admin')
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
  await userEvent.type(
    await screen.findByLabelText('Authenticator code or backup code'),
    '123456'
  )
  await userEvent.click(screen.getByRole('button', { name: 'Verify' }))
  await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
  const signal = post.mock.calls[0][2]?.signal
  denyBatch = true
  await act(async () => {
    await client.refetchQueries({
      queryKey: ['promotion-star', 1, 'admin', 'review-batch', 52],
    })
  })
  expect(
    await screen.findByText('Failed to load Promotion Star data')
  ).toBeVisible()
  expect(
    screen.queryByText('Private batch 52 receipt evidence')
  ).not.toBeInTheDocument()
  expect(
    screen.queryByLabelText('Authenticator code or backup code')
  ).not.toBeInTheDocument()
  expect(signal?.aborted).toBe(true)
  await act(async () =>
    resolveProof({
      data: {
        success: true,
        data: {
          proof_token: 'late-proof',
          scope,
          method: '2fa',
          expires_at: Math.floor(Date.now() / 1000) + 60,
        },
      },
    })
  )
  expect(
    post.mock.calls.filter(([url]) => url.endsWith('/execute'))
  ).toHaveLength(0)
  expect(
    screen.queryByText('Promotion Star access is unavailable')
  ).not.toBeInTheDocument()
})

it.each([
  { status: 403, code: 'AUTH_INSUFFICIENT_PRIVILEGE' },
  { status: 401, code: 'AUTH_SESSION_INVALID' },
])(
  'a final command failure $status/$code clears the administrator scope without replay',
  async ({ status, code }) => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 1, username: 'admin', role: 100 })
    const scope = 'admin.promotion_star.review_batch'
    vi.spyOn(api, 'get').mockImplementation(async (url) => {
      if (url === '/api/verify/methods') {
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
      if (url.endsWith('/review-batches/52')) {
        return { data: { success: true, data: batchPage(52) } }
      }
      return {
        data: {
          success: true,
          data: { items: [], total: 0, p: 1, page_size: 20 },
        },
      }
    })
    const post = vi.spyOn(api, 'post').mockImplementation(async (url) => {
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
      throw batchAccessError(status, { code })
    })
    client.setQueryData(
      ['promotion-star', 1, 'admin', 'profile', 7],
      adminProfile
    )
    renderFeature(<PromotionReview batchId={52} />, 'admin')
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
    await userEvent.type(
      await screen.findByLabelText('Authenticator code or backup code'),
      '123456'
    )
    await userEvent.click(screen.getByRole('button', { name: 'Verify' }))
    expect(
      await screen.findByText('Promotion Star access is unavailable')
    ).toBeVisible()
    expect(
      client
        .getQueryCache()
        .findAll({ queryKey: ['promotion-star', 1, 'admin'] })
    ).toHaveLength(0)
    expect(
      post.mock.calls.filter(([url]) => url.endsWith('/execute'))
    ).toHaveLength(1)
    expect(
      post.mock.calls.filter(([url]) => url === '/api/verify')
    ).toHaveLength(1)
  }
)

it('a non-batch query does not opt into the batch-object exception even for its exact code', async () => {
  vi.spyOn(api, 'get').mockRejectedValue(
    batchAccessError(403, { code: 'PROMOTION_STAR_BATCH_ACCESS_DENIED' })
  )
  renderFeature(<PromotionInvitees filters={filters} />)
  expect(
    await screen.findByText('Promotion Star access is unavailable')
  ).toBeVisible()
  expect(useAuthStore.getState().auth.user?.promotion_star_enabled).toBe(false)
})

it('failed business responses show an error rather than empty success and retry the same scope', async () => {
  vi.spyOn(api, 'get')
    .mockResolvedValueOnce({ data: { success: false, message: 'Unavailable' } })
    .mockResolvedValue({
      data: {
        success: true,
        data: { items: [], total: 0, p: 1, page_size: 20 },
      },
    })
  renderFeature(<PromotionLedger filters={filters} />)
  await screen.findByText('Failed to load Promotion Star data')
  expect(screen.queryByText('No records')).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
  expect(await screen.findByText('No records')).toBeVisible()
})

it('ledger keeps the summary grain and does not expose individual request drilldowns', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        items: [
          {
            id: 1,
            day: '2026-11-22',
            user_id: 7,
            invitee_user_id: 18,
            source: 'wallet_usage',
            kind: 'refund',
            rule_id: 3,
            rate_bps: 1250,
            basis_quota: '-500000',
            commission_quota: '-62500',
            public_reason: 'Corrected duplicate charge',
            request_id: 'private-request',
          },
        ],
        total: 1,
        p: 1,
        page_size: 20,
      },
    },
  })
  renderFeature(<PromotionLedger filters={filters} />)
  const row = await screen.findByRole('row', {
    name: /Corrected duplicate charge/,
  })
  expect(within(row).getByText('2026-11-22')).toBeVisible()
  expect(within(row).getByText('12.5%')).toBeVisible()
  expect(screen.queryByText('private-request')).not.toBeInTheDocument()
  expect(within(row).queryByRole('button')).not.toBeInTheDocument()
  expect(within(row).queryByRole('link')).not.toBeInTheDocument()
})

it('a role-10 administrator without the personal capability views targets without changing identity or reusing the prior target rows', async () => {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'admin', role: 10 })
  const actor = useAuthStore.getState().auth
  let resolveNext!: (value: { data: object }) => void
  const nextInvitees = new Promise<{ data: object }>((resolve) => {
    resolveNext = resolve
  })
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/promotion-star/admin/profiles/7') {
      return { data: { success: true, data: adminProfile } }
    }
    if (url === '/api/promotion-star/admin/profiles/8') {
      return {
        data: {
          success: true,
          data: {
            ...adminProfile,
            user_id: 8,
            username: 'target-eight',
            display_name: 'Target Eight',
          },
        },
      }
    }
    if (url === '/api/promotion-star/admin/profiles/7/invitees') {
      return {
        data: {
          success: true,
          data: {
            items: [
              { user_id: 18, display_name: 'Target seven invitee', ...totals },
            ],
            total: 1,
            p: 1,
            page_size: 20,
          },
        },
      }
    }
    if (url === '/api/promotion-star/admin/profiles/8/invitees') {
      return nextInvitees
    }
    throw new Error(`Unexpected promotion read: ${url}`)
  })
  const router = await renderPromotionView(
    '/promotion-star-admin/7?tab=invitees&start_date=2026-11-01&end_date=2026-11-22'
  )
  expect(await screen.findByText('Target seven invitee')).toBeVisible()
  expect(screen.getByText(/Viewing Promotion Star Target Seven/)).toBeVisible()
  expect(screen.getByText('Read only')).toBeVisible()
  expect(screen.getByRole('tab', { name: 'Direct invitees' })).toHaveAttribute(
    'aria-selected',
    'true'
  )
  expect(get).toHaveBeenCalledWith(
    '/api/promotion-star/admin/profiles/7/invitees',
    expect.objectContaining({ params: { ...filters, p: 1, page_size: 20 } })
  )

  await act(async () => {
    await router.navigate({
      to: '/promotion-star-admin/$userId',
      params: { userId: '8' },
      search: { tab: 'invitees', ...filters },
    })
  })
  await screen.findByText(/Viewing Promotion Star Target Eight/)
  expect(screen.queryByText('Target seven invitee')).not.toBeInTheDocument()
  await waitFor(() =>
    expect(get).toHaveBeenCalledWith(
      '/api/promotion-star/admin/profiles/8/invitees',
      expect.objectContaining({ params: { ...filters, p: 1, page_size: 20 } })
    )
  )
  await act(async () => {
    resolveNext({
      data: {
        success: true,
        data: {
          items: [
            { user_id: 19, display_name: 'Target eight invitee', ...totals },
          ],
          total: 1,
          p: 1,
          page_size: 20,
        },
      },
    })
  })
  expect(await screen.findByText('Target eight invitee')).toBeVisible()
  expect(screen.queryByText('Target seven invitee')).not.toBeInTheDocument()
  expect(useAuthStore.getState().auth).toBe(actor)
  expect(canViewPromotion(actor.user, 'self')).toBe(false)
  expect(
    get.mock.calls.every(([url]) =>
      url.startsWith('/api/promotion-star/admin/')
    )
  ).toBe(true)
})

it('a failed profile can be retried into a suspended deleted-user view that remains read only', async () => {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'admin', role: 10 })
  let profileReads = 0
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/promotion-star/admin/profiles/7') {
      profileReads += 1
      if (profileReads === 1) {
        return { data: { success: false, message: 'Profile unavailable' } }
      }
      return {
        data: {
          success: true,
          data: { ...adminProfile, status: 'suspended', user_deleted: true },
        },
      }
    }
    if (url === '/api/promotion-star/admin/profiles/7/rules') {
      return {
        data: {
          success: true,
          data: { items: [], total: 0, p: 1, page_size: 20 },
        },
      }
    }
    throw new Error(`Unexpected promotion read: ${url}`)
  })
  const post = vi.spyOn(api, 'post')
  const patch = vi.spyOn(api, 'patch')
  await renderPromotionView('/promotion-star-admin/7?tab=rules')
  expect(
    await screen.findByText('Promotion Star view is unavailable')
  ).toBeVisible()
  expect(screen.queryByRole('tab')).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
  expect(
    await screen.findByText(/Viewing Promotion Star Deleted user #7/)
  ).toBeVisible()
  expect(screen.getByText('Read only')).toBeVisible()
  expect(screen.getByText('Suspended')).toBeVisible()
  expect(
    screen.getByText(
      'Suspended: this user cannot currently access their Promotion Star pages.'
    )
  ).toBeVisible()
  expect(await screen.findByText('No records')).toBeVisible()
  expect(screen.getByRole('tab', { name: 'Rule history' })).toHaveAttribute(
    'aria-selected',
    'true'
  )
  expect(
    screen.queryByRole('button', {
      name: /Grant Promotion Star|Re-enable|Change commission rate|Append commission adjustment|Suspend$/,
    })
  ).not.toBeInTheDocument()
  expect(
    get.mock.calls.filter(
      ([url]) => url === '/api/promotion-star/admin/profiles/7'
    )
  ).toHaveLength(2)
  expect(post).not.toHaveBeenCalled()
  expect(patch).not.toHaveBeenCalled()
})

it('admin ledger drilldowns query only processed events for the row day, invitee, rule and kind', async () => {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'admin', role: 10 })
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/promotion-star/admin/profiles/7') {
      return { data: { success: true, data: adminProfile } }
    }
    if (url === '/api/promotion-star/admin/profiles/7/ledger') {
      return {
        data: {
          success: true,
          data: {
            items: [
              {
                id: 1,
                day: '2026-11-22',
                user_id: 7,
                invitee_user_id: 18,
                source: 'wallet_usage',
                kind: 'refund',
                rule_id: 3,
                rate_bps: 1250,
                basis_quota: '-500000',
                commission_quota: '-62500',
                public_reason: 'Refund reconciliation row',
              },
            ],
            total: 1,
            p: 1,
            page_size: 20,
          },
        },
      }
    }
    if (
      url === '/api/promotion-star/admin/profiles/7/events' ||
      url === '/api/promotion-star/admin/profiles/7/adjustments'
    ) {
      return {
        data: {
          success: true,
          data: { items: [], total: 0, p: 1, page_size: 20 },
        },
      }
    }
    throw new Error(`Unexpected promotion read: ${url}`)
  })
  await renderPromotionView(
    '/promotion-star-admin/7?tab=ledger&start_date=2026-11-01&end_date=2026-11-22'
  )
  const row = await screen.findByRole('row', {
    name: /Refund reconciliation row/,
  })
  const link = within(row).getByRole('button', {
    name: 'Reconciliation details',
  })
  const href = new URL(
    link.getAttribute('href') ?? '',
    'https://console.example'
  )
  expect(href.pathname).toBe('/promotion-star-admin/7')
  expect(Object.fromEntries(href.searchParams)).toEqual({
    tab: 'events',
    start_date: '2026-11-22',
    end_date: '2026-11-22',
    invitee_user_id: '18',
    rule_id: '3',
    kind: 'refund',
    source: 'wallet_usage',
    state: 'processed',
  })
  await userEvent.click(link)
  expect(
    await screen.findByText('No consumption or refund events')
  ).toBeVisible()
  expect(get).toHaveBeenCalledWith(
    '/api/promotion-star/admin/profiles/7/events',
    expect.objectContaining({
      params: {
        start_date: '2026-11-22',
        end_date: '2026-11-22',
        invitee_user_id: 18,
        rule_id: 3,
        kind: 'refund',
        source: 'wallet_usage',
        state: 'processed',
        p: 1,
        page_size: 20,
      },
    })
  )
})

it('resetting event filters survives a date change and searching unchanged filters fetches fresh results', async () => {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'admin', role: 10 })
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/promotion-star/admin/profiles/7') {
      return { data: { success: true, data: adminProfile } }
    }
    if (
      url === '/api/promotion-star/admin/profiles/7/events' ||
      url === '/api/promotion-star/admin/profiles/7/adjustments'
    ) {
      return {
        data: {
          success: true,
          data: { items: [], total: 0, p: 1, page_size: 20 },
        },
      }
    }
    throw new Error(`Unexpected promotion read: ${url}`)
  })
  const router = await renderPromotionView(
    '/promotion-star-admin/7?tab=events&start_date=2020-01-01&end_date=2020-01-22&invitee_user_id=18&rule_id=3&kind=refund&source=wallet_usage&state=processed&record=request%3Aold-record'
  )
  await screen.findByText('No consumption or refund events')
  expect(screen.getByLabelText('Invitee user ID')).toHaveValue('18')
  expect(screen.getByLabelText('Record ID')).toHaveValue('request:old-record')
  await userEvent.click(screen.getByRole('button', { name: 'Reset' }))
  await waitFor(() =>
    expect(router.state.location.search).toEqual({
      tab: 'events',
      start_date: '2020-01-01',
      end_date: '2020-01-22',
    })
  )
  expect(screen.getByLabelText('Invitee user ID')).toHaveValue('')
  expect(screen.getByLabelText('Record ID')).toHaveValue('')
  await userEvent.click(screen.getByRole('button', { name: '2020-01-22' }))
  await userEvent.selectOptions(
    await screen.findByRole('combobox', { name: 'Choose the Year' }),
    '2020'
  )
  await userEvent.selectOptions(
    screen.getByRole('combobox', { name: 'Choose the Month' }),
    '0'
  )
  await userEvent.click(
    await screen.findByRole('button', { name: /January 21st, 2020/ })
  )
  await userEvent.keyboard('{Escape}')
  await waitFor(() =>
    expect(router.state.location.search).toEqual({
      tab: 'events',
      start_date: '2020-01-01',
      end_date: '2020-01-21',
    })
  )
  expect(screen.getByLabelText('Invitee user ID')).toHaveValue('')
  expect(screen.getByLabelText('Record ID')).toHaveValue('')
  const expectedParams = {
    start_date: '2020-01-01',
    end_date: '2020-01-21',
    p: 1,
    page_size: 20,
  }
  await waitFor(() =>
    expect(get).toHaveBeenCalledWith(
      '/api/promotion-star/admin/profiles/7/events',
      expect.objectContaining({ params: expectedParams })
    )
  )
  const previousReads = get.mock.calls.filter(([url]) =>
    url.endsWith('/events')
  ).length
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Search' })).toBeEnabled()
  )
  await userEvent.click(screen.getByRole('button', { name: 'Search' }))
  await waitFor(() =>
    expect(
      get.mock.calls.filter(([url]) => url.endsWith('/events'))
    ).toHaveLength(previousReads + 1)
  )
  expect(get).toHaveBeenLastCalledWith(
    '/api/promotion-star/admin/profiles/7/events',
    expect.objectContaining({ params: expectedParams })
  )
})

it('admin summaries use the dated overview endpoint rather than the undated profile endpoint', async () => {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'admin', role: 100 })
  const data: PromotionOverview = {
    profile,
    totals,
    daily: [],
    pending_review: false,
    updated_through: null,
  }
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url !== '/api/promotion-star/admin/profiles/7/overview') {
      return { data: { success: false, message: 'Invalid parameters' } }
    }
    return { data: { success: true, data } }
  })
  renderFeature(<PromotionSummary filters={filters} targetId={7} />, 'admin')
  expect(await screen.findByText('No pending review')).toBeVisible()
  expect(get).toHaveBeenCalledWith(
    '/api/promotion-star/admin/profiles/7/overview',
    expect.objectContaining({ params: filters })
  )
})

it('overview displays server totals, last-update semantics, and pending processing without treating it as completed', async () => {
  const data: PromotionOverview = {
    profile,
    totals,
    daily: [],
    pending_review: true,
    updated_through: 1795305600000,
  }
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data } })
  renderFeature(<PromotionSummary filters={filters} />)
  expect(await screen.findByText('Processing or pending review')).toBeVisible()
  expect(screen.getByText(/Last updated/)).toBeVisible()
  expect(screen.getByText('Net consumption commission')).toBeVisible()
  expect(screen.getByText('$0.15')).toBeVisible()
  expect(
    await screen.findByText('No promotion activity in this period')
  ).toBeVisible()
})
