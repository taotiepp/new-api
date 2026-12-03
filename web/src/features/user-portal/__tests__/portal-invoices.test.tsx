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
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import type { ReactElement, ReactNode } from 'react'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, describe, expect, test, vi } from 'vitest'

import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { PortalBillPanel } from '../components/portal-bill-panel'

const getUserBills = vi.hoisted(() => vi.fn())
const listUserInvoices = vi.hoisted(() => vi.fn())
const issueUserInvoice = vi.hoisted(() => vi.fn())
const voidUserInvoice = vi.hoisted(() => vi.fn())

vi.mock('@tanstack/react-router', () => ({
  Link: (props: { to: string; children: ReactNode; className?: string }) => (
    <a className={props.className} href={props.to}>
      {props.children}
    </a>
  ),
}))

vi.mock('@visactor/react-vchart', () => ({
  VChart: () => null,
}))

vi.mock('@/hooks/use-status', () => ({
  useStatus: () => ({ status: { system_name: 'Test' }, loading: false }),
}))

vi.mock('@/features/dashboard/api', () => ({
  getUserBills,
  listUserInvoices,
  issueUserInvoice,
  voidUserInvoice,
  getUserQuotaDates: vi.fn(),
}))

vi.mock('sonner', () => ({
  toast: { error: vi.fn(), success: vi.fn() },
}))

const i18n = createInstance()
await i18n.use(initReactI18next).init({
  lng: 'en',
  resources: { en: { translation: {} } },
  initAsync: false,
})

const clients: QueryClient[] = []

function renderPanel(ui: ReactElement) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  return render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>{ui}</QueryClientProvider>
    </I18nextProvider>
  )
}

afterEach(() => {
  for (const client of clients) client.clear()
  clients.length = 0
  useAuthStore.getState().auth.reset()
  vi.clearAllMocks()
})

describe('portal invoice history', () => {
  test('issues only the uninvoiced remainder and keeps the earlier invoice', async () => {
    useAuthStore.getState().auth.setUser({
      id: 7,
      username: 'ada',
      display_name: 'Ada',
      role: ROLE.USER,
    })
    getUserBills.mockResolvedValue({
      success: true,
      data: {
        period: '2026-10',
        quota: 150,
        count: 3,
        token_used: 55,
        items: [],
        trend: [],
      },
    })
    listUserInvoices.mockResolvedValue({
      success: true,
      data: {
        invoices: [
          {
            id: 1,
            number: 'INV-2026-10-0007-01',
            period: '2026-10',
            sequence: 1,
            quota: 100,
            count: 2,
            token_used: 40,
            created_at: 1_760_000_000,
            items: [
              {
                model_name: 'gpt-a',
                quota: 100,
                count: 2,
                token_used: 40,
              },
            ],
          },
        ],
        uninvoiced: {
          quota: 50,
          count: 1,
          token_used: 15,
          items: [{ model_name: 'gpt-a', quota: 50, count: 1, token_used: 15 }],
        },
      },
    })
    issueUserInvoice.mockResolvedValue({
      success: true,
      data: {
        id: 2,
        number: 'INV-2026-10-0007-02',
        period: '2026-10',
        sequence: 2,
        quota: 50,
        count: 1,
        token_used: 15,
        created_at: 1_760_100_000,
        items: [{ model_name: 'gpt-a', quota: 50, count: 1, token_used: 15 }],
        issuer: {
          name: 'Cursor',
          line1: '801 West End Avenue',
          line2: '',
          city: 'New York',
          region: 'New York',
          postal_code: '10025',
          country: 'United States',
          phone: '+1 831-425-9504',
          email: 'hi@cursor.com',
        },
        bill_to: {
          name: 'Ada Zhang',
          line1: 'zhongguandonglu',
          line2: 'haidian',
          city: 'Beijing',
          region: '',
          postal_code: '100010',
          country: 'China',
          phone: '',
          email: 'ada@example.com',
        },
      },
    })

    const user = userEvent.setup()
    renderPanel(<PortalBillPanel />)

    expect(await screen.findByText('Exportable balance')).toBeInTheDocument()
    expect(screen.getByText('Export records')).toBeInTheDocument()
    expect(await screen.findByText('INV-2026-10-0007-01')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Export invoice' }))

    expect(await screen.findByText('INV-2026-10-0007-02')).toBeInTheDocument()
    expect(screen.getByText('Ada Zhang')).toBeInTheDocument()
    expect(screen.getByText(/hi@cursor.com/)).toBeInTheDocument()
    expect(screen.getByText('INV-2026-10-0007-01')).toBeInTheDocument()
    await waitFor(() => {
      expect(issueUserInvoice).toHaveBeenCalledWith(
        expect.objectContaining({
          period: expect.stringMatching(/^\d{4}-\d{2}$/),
        })
      )
    })
  })

  test('shows the invoice as Cloud Service and the models on the bill', async () => {
    useAuthStore.getState().auth.setUser({
      id: 7,
      username: 'ada',
      role: ROLE.USER,
    })
    getUserBills.mockResolvedValue({
      success: true,
      data: {
        period: '2026-10',
        quota: 100,
        count: 3,
        token_used: 40,
        items: [],
        trend: [],
      },
    })
    listUserInvoices.mockResolvedValue({
      success: true,
      data: {
        invoices: [
          {
            id: 1,
            number: 'INV-2026-10-0007-01',
            period: '2026-10',
            sequence: 1,
            quota: 100,
            count: 3,
            token_used: 40,
            created_at: 1_760_000_000,
            items: [
              { model_name: 'gpt-a', quota: 80, count: 2, token_used: 30 },
              { model_name: 'claude-b', quota: 20, count: 1, token_used: 10 },
            ],
          },
        ],
        uninvoiced: { quota: 0, count: 0, token_used: 0, items: [] },
      },
    })

    const user = userEvent.setup()
    renderPanel(<PortalBillPanel />)

    await user.click(
      await screen.findByRole('button', { name: 'View invoice' })
    )
    expect(await screen.findByText('Cloud Service')).toBeInTheDocument()
    expect(screen.queryByText('gpt-a')).not.toBeInTheDocument()
    expect(screen.queryByText('claude-b')).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Close' }))
    await user.click(screen.getByRole('button', { name: 'Export bill' }))
    expect(
      await screen.findByRole('heading', { name: 'Usage statement' })
    ).toBeInTheDocument()
    expect(screen.getByText('gpt-a')).toBeInTheDocument()
    expect(screen.getByText('claude-b')).toBeInTheDocument()
    expect(issueUserInvoice).not.toHaveBeenCalled()
  })

  test('disables another export when nothing remains', async () => {
    useAuthStore.getState().auth.setUser({
      id: 7,
      username: 'ada',
      role: ROLE.USER,
    })
    getUserBills.mockResolvedValue({
      success: true,
      data: {
        period: '2026-10',
        quota: 100,
        count: 2,
        token_used: 40,
        items: [],
        trend: [],
      },
    })
    listUserInvoices.mockResolvedValue({
      success: true,
      data: {
        invoices: [
          {
            id: 1,
            number: 'INV-2026-10-0007-01',
            period: '2026-10',
            sequence: 1,
            quota: 100,
            count: 2,
            token_used: 40,
            created_at: 1_760_000_000,
            items: [],
          },
        ],
        uninvoiced: { quota: 0, count: 0, token_used: 0, items: [] },
      },
    })

    renderPanel(<PortalBillPanel />)

    expect(await screen.findByText('INV-2026-10-0007-01')).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Export invoice' })
    ).toBeDisabled()
    expect(issueUserInvoice).not.toHaveBeenCalled()
  })

  test('links to billing details when the invoice profile is missing', async () => {
    useAuthStore.getState().auth.setUser({
      id: 7,
      username: 'ada',
      role: ROLE.USER,
    })
    getUserBills.mockResolvedValue({
      success: true,
      data: {
        period: '2026-10',
        quota: 20,
        count: 1,
        token_used: 4,
        items: [],
        trend: [],
      },
    })
    listUserInvoices.mockResolvedValue({
      success: true,
      data: {
        invoices: [],
        uninvoiced: { quota: 20, count: 1, token_used: 4, items: [] },
        bill_to_ready: false,
      },
    })

    renderPanel(<PortalBillPanel />)

    expect(
      await screen.findByText(
        'Billing details are required before an invoice can be issued.'
      )
    ).toBeInTheDocument()
    expect(
      screen.getByRole('link', { name: 'Operations management' })
    ).toHaveAttribute('href', '/app/operations')
    expect(
      screen.queryByRole('heading', { name: 'Billing details' })
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Export invoice' })
    ).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Export bill' })).toBeDisabled()
    expect(issueUserInvoice).not.toHaveBeenCalled()
  })

  test('marks the invoice void and allows another export after the list reloads', async () => {
    useAuthStore.getState().auth.setUser({
      id: 7,
      username: 'ada',
      role: ROLE.USER,
    })
    getUserBills.mockResolvedValue({
      success: true,
      data: {
        period: '2026-10',
        quota: 100,
        count: 2,
        token_used: 40,
        items: [],
        trend: [],
      },
    })
    let loaded = 0
    listUserInvoices.mockImplementation(async () => {
      loaded += 1
      const voided = loaded > 1
      return {
        success: true,
        data: {
          invoices: [
            {
              id: 4,
              number: 'INV-2026-10-0007-01',
              period: '2026-10',
              sequence: 1,
              quota: 100,
              count: 2,
              token_used: 40,
              status: voided ? 'void' : 'issued',
              created_at: 1_760_000_000,
              items: [
                { model_name: 'gpt-a', quota: 100, count: 2, token_used: 40 },
              ],
            },
          ],
          uninvoiced: voided
            ? {
                quota: 100,
                count: 2,
                token_used: 40,
                items: [
                  { model_name: 'gpt-a', quota: 100, count: 2, token_used: 40 },
                ],
              }
            : { quota: 0, count: 0, token_used: 0, items: [] },
          bill_to_ready: true,
        },
      }
    })
    voidUserInvoice.mockResolvedValue({
      success: true,
      data: {
        id: 4,
        number: 'INV-2026-10-0007-01',
        period: '2026-10',
        sequence: 1,
        quota: 100,
        count: 2,
        token_used: 40,
        status: 'void',
        voided_at: 1_760_200_000,
        created_at: 1_760_000_000,
        items: [{ model_name: 'gpt-a', quota: 100, count: 2, token_used: 40 }],
      },
    })

    const user = userEvent.setup()
    renderPanel(<PortalBillPanel />)

    expect(await screen.findByText('Issued')).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Export invoice' })
    ).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'Void invoice' }))
    const dialog = await screen.findByRole('alertdialog')
    await user.click(
      within(dialog).getByRole('button', { name: 'Void invoice' })
    )

    expect(await screen.findByText('Voided')).toBeInTheDocument()
    await waitFor(() => {
      expect(
        screen.getByRole('button', { name: 'Export invoice' })
      ).toBeEnabled()
    })
    expect(voidUserInvoice).toHaveBeenCalledWith(4, { user_id: undefined })
  })
})
