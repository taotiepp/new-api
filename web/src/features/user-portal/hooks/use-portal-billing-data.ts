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
import { useQuery } from '@tanstack/react-query'

import {
  getUserBills,
  getUserKeyQuota,
  getUserQuotaDates,
  getUserSourceIPs,
  listUserInvoices,
} from '@/features/dashboard/api'
import type { KeyQuotaItem } from '@/features/dashboard/types'
import { requireServerSuccess } from '@/lib/server-error-message'
import { computeTimeRange } from '@/lib/time'

import {
  PORTAL_BILL_TREND_MONTHS,
  PORTAL_BILLING_MAX_RANGE_SECONDS,
  isPortalBillingRangeTooLong,
  type PortalBillingRow,
} from '../lib/billing'

export function usePortalBillingData(
  start: Date,
  end: Date,
  maxRangeSeconds = PORTAL_BILLING_MAX_RANGE_SECONDS,
  userId?: number
) {
  const rangeTooLong = isPortalBillingRangeTooLong(start, end, maxRangeSeconds)
  const timeRange = computeTimeRange(1, start, end)

  const quotaQuery = useQuery({
    queryKey: ['user-portal', 'billing', 'quota', timeRange, userId ?? 0],
    enabled: !rangeTooLong,
    queryFn: async () => {
      const result = requireServerSuccess(
        await getUserQuotaDates(
          {
            start_timestamp: timeRange.start_timestamp,
            end_timestamp: timeRange.end_timestamp,
            user_id: userId,
          },
          false
        )
      )
      return (result.data ?? []) as PortalBillingRow[]
    },
  })

  return {
    rangeTooLong,
    quotaRows: quotaQuery.data ?? [],
    isLoading: !rangeTooLong && quotaQuery.isLoading,
    isError: quotaQuery.isError,
  }
}

export function usePortalKeyUsage(
  start: Date,
  end: Date,
  maxRangeSeconds = PORTAL_BILLING_MAX_RANGE_SECONDS,
  userId?: number
) {
  const rangeTooLong = isPortalBillingRangeTooLong(start, end, maxRangeSeconds)
  const timeRange = computeTimeRange(1, start, end)

  const keyQuery = useQuery({
    queryKey: ['user-portal', 'billing', 'keys', timeRange, userId ?? 0],
    enabled: !rangeTooLong,
    queryFn: async () => {
      const result = requireServerSuccess(
        await getUserKeyQuota({
          start_timestamp: timeRange.start_timestamp,
          end_timestamp: timeRange.end_timestamp,
          user_id: userId,
        })
      )
      return (result.data ?? []) as KeyQuotaItem[]
    },
  })

  return {
    rangeTooLong,
    rows: keyQuery.data ?? [],
    isLoading: !rangeTooLong && keyQuery.isLoading,
    isError: keyQuery.isError,
    refetch: keyQuery.refetch,
  }
}

export function usePortalSourceIPs(
  start: Date,
  end: Date,
  modelName: string | null,
  maxRangeSeconds = PORTAL_BILLING_MAX_RANGE_SECONDS,
  userId?: number
) {
  const rangeTooLong = isPortalBillingRangeTooLong(start, end, maxRangeSeconds)
  const timeRange = computeTimeRange(1, start, end)

  const sourceQuery = useQuery({
    queryKey: [
      'user-portal',
      'billing',
      'source-ips',
      timeRange,
      modelName,
      userId ?? 0,
    ],
    enabled: !rangeTooLong,
    queryFn: async () => {
      const result = requireServerSuccess(
        await getUserSourceIPs({
          start_timestamp: timeRange.start_timestamp,
          end_timestamp: timeRange.end_timestamp,
          model_name: modelName ? modelName : undefined,
          unnamed_model: modelName === '' ? 1 : undefined,
          user_id: userId,
        })
      )
      return result.data ?? []
    },
  })

  return {
    rows: sourceQuery.data ?? [],
    isLoading: !rangeTooLong && sourceQuery.isLoading,
    isError: sourceQuery.isError,
    refetch: sourceQuery.refetch,
  }
}

export function usePortalBills(period: string, userId?: number) {
  return useQuery({
    queryKey: [
      'user-portal',
      'bills',
      period,
      PORTAL_BILL_TREND_MONTHS,
      userId ?? 0,
    ],
    enabled: period.length > 0,
    queryFn: async () =>
      requireServerSuccess(
        await getUserBills({
          period,
          months: PORTAL_BILL_TREND_MONTHS,
          user_id: userId,
        })
      ).data,
  })
}

export function usePortalInvoices(period: string, userId?: number) {
  return useQuery({
    queryKey: ['user-portal', 'invoices', period, userId ?? 0],
    enabled: period.length > 0,
    queryFn: async () =>
      requireServerSuccess(
        await listUserInvoices({
          period,
          user_id: userId,
        })
      ).data,
  })
}
