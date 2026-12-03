import type { InvoiceParty } from '@/features/profile/types'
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

import type {
  FlowQuotaDataItem,
  KeyQuotaItem,
  QuotaDataItem,
  UptimeGroupResult,
} from './types'

// ============================================================================
// Dashboard APIs
// ============================================================================

// ----------------------------------------------------------------------------
// Quota & Usage Data
// ----------------------------------------------------------------------------

// Get user quota data within a time range
// Admin users get all users' data by default.
export async function getUserQuotaDates(
  params: {
    start_timestamp: number
    end_timestamp: number
    default_time?: string
    username?: string
    user_id?: number
  },
  isAdmin = false
) {
  const endpoint = isAdmin ? '/api/data' : '/api/data/self'
  const res = await api.get<{ success: boolean; data: QuotaDataItem[] }>(
    endpoint,
    { params }
  )
  return res.data
}

export async function getUserKeyQuota(params: {
  start_timestamp: number
  end_timestamp: number
  user_id?: number
}) {
  const res = await api.get<{ success: boolean; data: KeyQuotaItem[] }>(
    '/api/data/self/keys',
    { params }
  )
  return res.data
}

export type SourceIPItem = {
  ip: string
  count: number
  location: string
  keys: string[]
}

export async function getUserSourceIPs(params: {
  start_timestamp: number
  end_timestamp: number
  model_name?: string
  unnamed_model?: 1
  user_id?: number
}) {
  const res = await api.get<{ success: boolean; data: SourceIPItem[] }>(
    '/api/log/self/source-ips',
    { params }
  )
  return res.data
}

export async function getUserBills(params: {
  period: string
  months?: number
  user_id?: number
}) {
  const res = await api.get<{
    success: boolean
    data: {
      period: string
      quota: number
      count: number
      token_used: number
      items: Array<{
        model_name: string
        quota: number
        count: number
        token_used: number
      }>
      trend: Array<{
        period: string
        quota: number
        count: number
        token_used: number
      }>
      regular_balance?: number
      test_credit?: number
      adjustments?: UserMonthAdjustment[]
    }
  }>('/api/bills/self', { params })
  return res.data
}

export type UserInvoiceItem = {
  model_name: string
  quota: number
  count: number
  token_used: number
}

export type UserInvoice = {
  id: number
  number: string
  period: string
  sequence: number
  quota: number
  count: number
  token_used: number
  status?: string
  voided_at?: number
  created_at: number
  items: UserInvoiceItem[]
  issuer?: InvoiceParty
  bill_to?: InvoiceParty
}

export type UserInvoiceHistory = {
  invoices: UserInvoice[]
  uninvoiced: {
    quota: number
    count: number
    token_used: number
    items: UserInvoiceItem[]
  }
  issuer?: InvoiceParty
  bill_to?: InvoiceParty
  bill_to_ready?: boolean
}

export async function listUserInvoices(params: {
  period: string
  user_id?: number
}) {
  const res = await api.get<{
    success: boolean
    message?: string
    data: UserInvoiceHistory
  }>('/api/bills/invoices', { params })
  return res.data
}

export type UserMonthAdjustment = {
  id: number
  user_id: number
  period: string
  bucket: 'regular' | 'test' | string
  quota: number
  note: string
  created_at: number
  invoice_id: number
}

export async function createMonthAdjustment(body: {
  user_id?: number
  period: string
  bucket: 'regular' | 'test'
  quota: number
  note: string
}) {
  const res = await api.post<{
    success: boolean
    message?: string
    data: UserMonthAdjustment
  }>('/api/bills/adjustments', body)
  return res.data
}

export async function issueUserInvoice(params: {
  period: string
  user_id?: number
}) {
  const res = await api.post<{
    success: boolean
    message?: string
    data: UserInvoice
  }>('/api/bills/invoices', undefined, { params })
  return res.data
}

export async function voidUserInvoice(
  invoiceId: number,
  params: { user_id?: number }
) {
  const res = await api.post<{
    success: boolean
    message?: string
    data: UserInvoice
  }>(`/api/bills/invoices/${invoiceId}/void`, undefined, { params })
  return res.data
}

// ----------------------------------------------------------------------------
// System Monitoring
// ----------------------------------------------------------------------------

export async function getUserQuotaDataByUsers(params: {
  start_timestamp: number
  end_timestamp: number
}) {
  const res = await api.get<{ success: boolean; data: QuotaDataItem[] }>(
    '/api/data/users',
    { params }
  )
  return res.data
}

export async function getFlowQuotaDates(
  params: {
    start_timestamp: number
    end_timestamp: number
    default_time?: string
    username?: string
  },
  isAdmin = false
) {
  const endpoint = isAdmin ? '/api/data/flow' : '/api/data/flow/self'
  const res = await api.get<{
    success: boolean
    data?: FlowQuotaDataItem[]
    message?: string
  }>(endpoint, { params })
  return res.data
}

// Get uptime monitoring status for all services
export async function getUptimeStatus() {
  const res = await api.get<{ success: boolean; data: UptimeGroupResult[] }>(
    '/api/uptime/status'
  )
  return res.data
}
