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
import { useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { Download, FileText } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import {
  issueUserInvoice,
  voidUserInvoice,
  type UserInvoice,
  type UserInvoiceHistory,
} from '@/features/dashboard/api'
import { usePricingCurrency } from '@/lib/currency'
import dayjs from '@/lib/dayjs'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'
import { dateToUnixTimestamp } from '@/lib/time'
import { useAuthStore } from '@/stores/auth-store'

import {
  usePortalBills,
  usePortalInvoices,
} from '../hooks/use-portal-billing-data'
import {
  usePortalSubjectUser,
  type PortalSubjectUser,
} from '../hooks/use-portal-subject-user'
import {
  buildPortalCostTrend,
  createPortalBillMonthRange,
  listPortalBillMonths,
  summarizePortalBillingByModel,
} from '../lib/billing'
import { PortalBillAdmin } from './portal-bill-admin'
import { PortalBillInvoiceDialog } from './portal-bill-invoice-dialog'
import { PortalBillModelChart } from './portal-bill-model-chart'
import { PortalBillStatementDialog } from './portal-bill-statement-dialog'
import { PortalBillingChart } from './portal-billing-chart'
import { PortalInvoiceHistory } from './portal-invoice-history'
import { PortalSubjectUserPicker } from './portal-subject-user-picker'

type PortalBillPanelProps = {
  initialSubject?: PortalSubjectUser | null
  initialPeriod?: string
}

export function PortalBillPanel(props: PortalBillPanelProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const selfUserId = useAuthStore((state) => state.auth.user?.id ?? 0)
  const { currency: catalogCurrency, formatQuota } = usePricingCurrency()
  const months = useMemo(() => listPortalBillMonths(), [])
  const [monthValue, setMonthValue] = useState(
    months.some((month) => month.value === props.initialPeriod)
      ? (props.initialPeriod ?? '')
      : (months[0]?.value ?? '')
  )
  const [invoiceOpen, setInvoiceOpen] = useState(false)
  const [statementOpen, setStatementOpen] = useState(false)
  const [activeInvoice, setActiveInvoice] = useState<UserInvoice | null>(null)
  const [issuing, setIssuing] = useState(false)
  const [voidTarget, setVoidTarget] = useState<UserInvoice | null>(null)
  const [voiding, setVoiding] = useState(false)
  const subjectUser = usePortalSubjectUser(props.initialSubject)
  const selectedMonth =
    months.find((month) => month.value === monthValue) ?? months[0]
  const range = useMemo(
    () => createPortalBillMonthRange(selectedMonth?.date ?? new Date()),
    [selectedMonth]
  )
  const bills = usePortalBills(monthValue, subjectUser.subjectUserId)
  const invoices = usePortalInvoices(monthValue, subjectUser.subjectUserId)
  const unknownModel = t('Unknown model')
  const othersLabel = t('Other models')
  const overview = bills.data
  const shares = useMemo(
    () =>
      summarizePortalBillingByModel(
        (overview?.items ?? []).map((item) => ({
          created_at: 0,
          model_name: item.model_name,
          quota: item.quota,
          count: item.count,
          token_used: item.token_used,
        })),
        unknownModel,
        othersLabel
      ),
    [othersLabel, overview?.items, unknownModel]
  )
  const trendPoints = useMemo(
    () => buildPortalCostTrend(overview?.trend ?? [], t('Cost trend')),
    [overview?.trend, t]
  )
  const trendTotal = useMemo(
    () =>
      (overview?.trend ?? []).reduce(
        (sum, month) => sum + (Number(month.quota) || 0),
        0
      ),
    [overview?.trend]
  )
  const isCurrentMonth = dayjs(selectedMonth?.date).isSame(new Date(), 'month')
  const uninvoiced = invoices.data?.uninvoiced
  const nothingNew =
    invoices.isSuccess &&
    (uninvoiced?.quota ?? 0) === 0 &&
    (uninvoiced?.count ?? 0) === 0 &&
    (uninvoiced?.token_used ?? 0) === 0
  const needsBillingDetails =
    invoices.isSuccess && invoices.data.bill_to_ready === false
  const history = invoices.data?.invoices ?? []
  const statementInvoices = history.filter(
    (invoice) => invoice.status !== 'void'
  )
  let exportableBalance = (
    <>
      {formatQuota(uninvoiced?.quota ?? 0)}
      <span className='text-muted-foreground ml-2 text-sm font-medium'>
        {catalogCurrency}
      </span>
    </>
  )
  if (invoices.isLoading) {
    exportableBalance = <Skeleton className='h-9 w-32' />
  } else if (invoices.isError) {
    exportableBalance = (
      <span className='text-muted-foreground text-base font-medium'>
        {t('Failed to load bills')}
      </span>
    )
  }

  const issueInvoice = async () => {
    setIssuing(true)
    try {
      const invoice = requireServerSuccess(
        await issueUserInvoice({
          period: monthValue,
          user_id: subjectUser.subjectUserId,
        })
      ).data
      setActiveInvoice(invoice)
      setInvoiceOpen(true)
      await queryClient.invalidateQueries({
        queryKey: ['user-portal', 'invoices', monthValue],
      })
    } catch (error) {
      if (
        error instanceof Error &&
        error.message === 'nothing new to invoice'
      ) {
        toast.error(t('Nothing new to invoice'))
        return
      }
      if (
        error instanceof Error &&
        error.message === 'invoice profile required'
      ) {
        toast.error(t('Set your billing details before exporting an invoice.'))
        return
      }
      handleServerError(error)
    } finally {
      setIssuing(false)
    }
  }

  const invoiceQueryKey = [
    'user-portal',
    'invoices',
    monthValue,
    subjectUser.subjectUserId ?? 0,
  ] as const

  const refreshInvoiceQueries = async () => {
    await queryClient.refetchQueries({ queryKey: invoiceQueryKey })
    await queryClient.invalidateQueries({
      queryKey: ['user-portal', 'bills', monthValue],
    })
  }

  const voidInvoice = async () => {
    if (!voidTarget) return
    setVoiding(true)
    try {
      const invoice = requireServerSuccess(
        await voidUserInvoice(voidTarget.id, {
          user_id: subjectUser.subjectUserId,
        })
      ).data
      if (activeInvoice?.id === invoice.id) {
        setActiveInvoice(invoice)
      }
      queryClient.setQueryData<UserInvoiceHistory>(
        invoiceQueryKey,
        (current) => {
          if (!current) return current
          return {
            ...current,
            invoices: current.invoices.map((item) =>
              item.id === invoice.id
                ? {
                    ...item,
                    status: invoice.status,
                    voided_at: invoice.voided_at,
                  }
                : item
            ),
          }
        }
      )
      setVoidTarget(null)
      toast.success(t('Invoice voided'))
      await refreshInvoiceQueries()
    } catch (error) {
      const message = error instanceof Error ? error.message : ''
      if (message === 'only the latest invoice can be voided') {
        toast.error(t('Only the latest invoice can be voided.'))
        return
      }
      if (message === 'invoice already void') {
        setVoidTarget(null)
        toast.error(t('This invoice is already void.'))
        await refreshInvoiceQueries()
        return
      }
      if (message === 'invoice cannot be voided') {
        toast.error(t('This invoice cannot be voided.'))
        return
      }
      if (message === 'invoice void exceeds the balance') {
        toast.error(
          t('Voiding this invoice would reduce the balance below zero.')
        )
        return
      }
      if (message === 'invoice not found') {
        toast.error(t('Invoice not found.'))
        return
      }
      handleServerError(error)
    } finally {
      setVoiding(false)
    }
  }

  return (
    <div className='flex w-full flex-col gap-6'>
      <header className='flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between'>
        <div className='flex flex-col gap-2'>
          <h1 className='text-2xl font-semibold tracking-tight text-[var(--portal-ink)]'>
            {t('Bill Management')}
          </h1>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Administrators issue invoices here. Test credit is deducted from the invoice automatically.'
            )}
          </p>
          {subjectUser.subject ? (
            <p className='text-sm text-[var(--portal-ink)]'>
              {t('Viewing {{username}}', {
                username: subjectUser.subject.username,
              })}
            </p>
          ) : null}
        </div>
        <div className='flex flex-wrap items-center gap-2'>
          <PortalSubjectUserPicker
            value={subjectUser.subject}
            onValueChange={subjectUser.setSubject}
          />
          <Select
            items={months.map((month) => ({
              value: month.value,
              label: month.value,
            }))}
            value={monthValue}
            onValueChange={(value) => {
              if (value) setMonthValue(value)
            }}
          >
            <SelectTrigger
              size='sm'
              className='w-40'
              aria-label={t('Billing period')}
            >
              <SelectValue>
                <span>{monthValue}</span>
              </SelectValue>
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {months.map((month) => (
                  <SelectItem key={month.value} value={month.value}>
                    {month.value}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
          <Button
            type='button'
            size='sm'
            onClick={() => {
              void issueInvoice()
            }}
            disabled={
              bills.isLoading ||
              bills.isError ||
              invoices.isLoading ||
              issuing ||
              nothingNew ||
              needsBillingDetails
            }
          >
            <Download className='size-3.5' />
            {t('Export invoice')}
          </Button>
          <Button
            type='button'
            size='sm'
            variant='outline'
            onClick={() => setStatementOpen(true)}
            disabled={
              invoices.isLoading ||
              invoices.isError ||
              statementInvoices.length === 0
            }
          >
            <FileText className='size-3.5' />
            {t('Export bill')}
          </Button>
          <Link
            to='/app/usage'
            search={{
              startTime: dateToUnixTimestamp(range.start),
              endTime: dateToUnixTimestamp(range.end),
            }}
            className='text-muted-foreground hover:text-foreground text-sm underline-offset-2 hover:underline'
          >
            {t('View daily usage')}
          </Link>
        </div>
      </header>

      {needsBillingDetails ? (
        <p className='text-sm text-[var(--portal-ink)]'>
          {t('Billing details are required before an invoice can be issued.')}{' '}
          <Link
            to='/app/operations'
            className='underline-offset-2 hover:underline'
          >
            {t('Operations management')}
          </Link>
        </p>
      ) : null}

      <p className='text-muted-foreground border-t border-[var(--portal-hairline)] pt-4 text-sm'>
        {isCurrentMonth
          ? t('This month is still accumulating.')
          : t('Bill overview')}
      </p>

      <div className='grid gap-3 xl:grid-cols-[minmax(14rem,18rem)_minmax(14rem,18rem)_minmax(0,1fr)]'>
        <article className='border-b border-[var(--portal-hairline)] py-5'>
          <p className='text-muted-foreground text-sm'>
            {t('{{month}} bill', { month: monthValue })}
          </p>
          <p className='mt-3 text-3xl font-semibold tracking-tight tabular-nums'>
            {bills.isLoading ? (
              <Skeleton className='h-9 w-32' />
            ) : (
              <>
                {formatQuota(overview?.quota ?? 0)}
                <span className='text-muted-foreground ml-2 text-sm font-medium'>
                  {catalogCurrency}
                </span>
              </>
            )}
          </p>
        </article>
        <article className='border-b border-[var(--portal-hairline)] py-5'>
          <p className='text-muted-foreground text-sm'>
            {t('Exportable balance')}
          </p>
          <p className='mt-3 text-3xl font-semibold tracking-tight tabular-nums'>
            {exportableBalance}
          </p>
          <p className='text-muted-foreground mt-2 text-sm tabular-nums'>
            {formatNumber(uninvoiced?.count ?? 0)} {t('Requests')}
            <span className='mx-2'>·</span>
            {formatNumber(uninvoiced?.token_used ?? 0)} {t('Tokens')}
          </p>
        </article>
        <PortalBillingChart
          title={t('Cost trend')}
          description={t('Last 6 months')}
          showEmptyBars
          points={trendPoints}
          totalQuota={trendTotal}
          loading={bills.isLoading}
        />
      </div>

      <PortalBillAdmin
        userId={subjectUser.subjectUserId ?? selfUserId}
        period={monthValue}
        adjustments={overview?.adjustments ?? []}
        formatQuota={formatQuota}
        onChanged={() => {
          void queryClient.invalidateQueries({
            queryKey: ['user-portal', 'invoices', monthValue],
          })
          void queryClient.invalidateQueries({
            queryKey: ['user-portal', 'bills', monthValue],
          })
        }}
      />
      <PortalInvoiceHistory
        loading={invoices.isLoading}
        error={invoices.isError}
        invoices={history}
        currency={catalogCurrency}
        formatQuota={formatQuota}
        voiding={voiding}
        onRetry={() => {
          void invoices.refetch()
        }}
        onOpen={(invoice) => {
          setActiveInvoice(invoice)
          setInvoiceOpen(true)
        }}
        onVoid={setVoidTarget}
      />
      <ConfirmDialog
        open={voidTarget !== null}
        onOpenChange={(open) => {
          if (!open && !voiding) setVoidTarget(null)
        }}
        title={t('Void {{number}}?', { number: voidTarget?.number ?? '' })}
        desc={t(
          'Its usage can be issued again, and any test credit it applied is returned.'
        )}
        confirmText={t('Void invoice')}
        destructive
        isLoading={voiding}
        handleConfirm={() => {
          void voidInvoice()
        }}
      />
      {bills.isError ? (
        <ErrorState className='min-h-48' title={t('Failed to load bills')} />
      ) : (
        <PortalBillModelChart shares={shares} loading={bills.isLoading} />
      )}
      <PortalBillInvoiceDialog
        open={invoiceOpen}
        onOpenChange={setInvoiceOpen}
        invoice={activeInvoice}
        issuer={invoices.data?.issuer}
        billTo={invoices.data?.bill_to}
      />
      <PortalBillStatementDialog
        open={statementOpen}
        onOpenChange={setStatementOpen}
        period={monthValue}
        invoices={history}
        issuer={invoices.data?.issuer}
        billTo={invoices.data?.bill_to}
      />
    </div>
  )
}
