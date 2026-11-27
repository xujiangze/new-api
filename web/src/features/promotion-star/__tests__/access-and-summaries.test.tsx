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

import { PromotionStarView } from '../admin-view'
import { PromotionAccess } from '../components/promotion-access'
import {
  PromotionInvitees,
  PromotionLedger,
} from '../components/promotion-records'
import { PromotionSummary } from '../components/promotion-summary'
import { canViewPromotion, requirePromotionAccess } from '../lib/access'
import { promotionAdminViewSearch } from '../lib/admin-view'
import type { PromotionAdminProfile, PromotionOverview } from '../types'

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
  })
  const page = createRoute({
    getParentRoute: () => auth,
    path: '/promotion-star-admin/$userId',
    validateSearch: promotionAdminViewSearch,
  })
  const router = createRouter({
    routeTree: root.addChildren([
      auth.addChildren([
        management,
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
