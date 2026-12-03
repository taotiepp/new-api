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
import { Download, Printer } from 'lucide-react'
import { useMemo, useRef } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import type { UserInvoice } from '@/features/dashboard/api'
import {
  invoiceAddressLines,
  readInvoiceParty,
} from '@/features/profile/lib/invoice-party'
import type { InvoiceParty } from '@/features/profile/types'
import { useStatus } from '@/hooks/use-status'
import { usePricingCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'

import {
  buildPortalBillStatementCsv,
  summarizeIssuedInvoiceItems,
} from '../lib/billing'
import { printPortalSheet } from '../lib/print-sheet'

type PortalBillStatementDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  period: string
  invoices: UserInvoice[]
  issuer?: InvoiceParty
  billTo?: InvoiceParty
}

function statementLineLabel(
  name: string,
  translate: (key: string) => string
): string {
  if (name === 'Test credit') return translate('Test credit')
  const prefix = 'Adjustment: '
  if (name.startsWith(prefix)) {
    return `${translate('Adjustment')}: ${name.slice(prefix.length)}`
  }
  if (name === 'Adjustment') return translate('Adjustment')
  return name || translate('Unknown model')
}

const STATEMENT_CSV_LABELS = {
  title: 'Statement',
  disclaimer:
    'Model usage for reconciliation. This statement is not an invoice.',
  period: 'Period',
  status: 'Invoices',
  currency: 'Currency',
  model: 'Model',
  tokens: 'Tokens',
  requests: 'Requests',
  quota: 'Quota',
  total: 'Total',
}

export function PortalBillStatementDialog(
  props: PortalBillStatementDialogProps
) {
  const { t } = useTranslation()
  const sheetRef = useRef<HTMLElement>(null)
  const { status } = useStatus()
  const { currency: catalogCurrency, formatQuota } = usePricingCurrency()
  const summary = useMemo(
    () => summarizeIssuedInvoiceItems(props.invoices),
    [props.invoices]
  )
  const issuerParty = readInvoiceParty(props.issuer)
  let issuerName = issuerParty.name
  if (!issuerName) {
    issuerName = String(status?.system_name ?? '').trim() || 'New API'
  }
  const issuerLines = invoiceAddressLines(issuerParty)
  const billToParty = readInvoiceParty(props.billTo)
  const billToLines = invoiceAddressLines(billToParty)
  const invoiceNumbers = summary.numbers.join(', ')
  const totals = summary.items.reduce(
    (acc, item) => ({
      quota: acc.quota + (Number(item.quota) || 0),
      count: acc.count + (Number(item.count) || 0),
      tokens: acc.tokens + (Number(item.token_used) || 0),
    }),
    { quota: 0, count: 0, tokens: 0 }
  )

  const handleDownloadCsv = () => {
    const csv = buildPortalBillStatementCsv({
      period: props.period,
      status: invoiceNumbers,
      currency: catalogCurrency,
      items: summary.items,
      labels: STATEMENT_CSV_LABELS,
    })
    const blob = new Blob([`\uFEFF${csv}`], { type: 'text/csv;charset=utf-8' })
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = `statement-${props.period}.csv`
    link.click()
    URL.revokeObjectURL(url)
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Usage statement')}
      description={t('Model usage in this period, for reconciliation.')}
      contentClassName='sm:max-w-3xl'
      footer={
        <div className='flex flex-wrap justify-end gap-2'>
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={handleDownloadCsv}
          >
            <Download className='size-3.5' />
            {t('Download CSV')}
          </Button>
          <Button
            type='button'
            size='sm'
            onClick={() => {
              const sheet = sheetRef.current
              if (sheet) printPortalSheet(sheet, 'Statement')
            }}
          >
            <Printer className='size-3.5' />
            {t('Print')}
          </Button>
        </div>
      }
    >
      <article
        ref={sheetRef}
        className='portal-invoice-sheet mx-auto w-full max-w-3xl bg-white p-2 text-neutral-900 sm:p-4'
      >
        <header className='flex flex-col gap-6 border-b border-neutral-200 pb-6 sm:flex-row sm:justify-between'>
          <div>
            <p className='text-xs tracking-[0.22em] text-neutral-500 uppercase'>
              STATEMENT
            </p>
            <h2 className='mt-2 text-2xl font-semibold tracking-tight'>
              {issuerName}
            </h2>
            <p className='mt-2 text-sm whitespace-pre-line text-neutral-600'>
              {issuerLines.join('\n')}
            </p>
          </div>
          <dl className='grid gap-2 text-sm sm:text-right'>
            <div>
              <dt className='text-neutral-500'>Billing Period</dt>
              <dd className='tabular-nums'>{props.period}</dd>
            </div>
            <div>
              <dt className='text-neutral-500'>Invoices</dt>
              <dd className='font-medium tabular-nums'>{invoiceNumbers}</dd>
            </div>
          </dl>
        </header>

        <section className='py-6'>
          <p className='text-xs tracking-wide text-neutral-500 uppercase'>
            Bill To
          </p>
          <p className='mt-2 font-medium'>{billToParty.name}</p>
          <p className='text-sm whitespace-pre-line text-neutral-600'>
            {billToLines.join('\n')}
          </p>
          <p className='mt-3 text-sm text-neutral-500'>
            Currency: {catalogCurrency}
          </p>
        </section>

        <table className='w-full border-collapse text-sm'>
          <thead>
            <tr className='border-b border-neutral-200 text-left'>
              <th className='py-2 font-medium'>Model</th>
              <th className='py-2 text-right font-medium'>Tokens</th>
              <th className='py-2 text-right font-medium'>Requests</th>
              <th className='py-2 text-right font-medium'>Amount</th>
            </tr>
          </thead>
          <tbody>
            {summary.items.map((item) => (
              <tr
                key={`${item.model_name}-${item.quota}-${item.count}-${item.token_used}`}
                className='border-b border-neutral-200'
              >
                <td className='py-2'>
                  {statementLineLabel(item.model_name, t)}
                </td>
                <td className='py-2 text-right tabular-nums'>
                  {formatNumber(item.token_used, 'en-US')}
                </td>
                <td className='py-2 text-right tabular-nums'>
                  {formatNumber(item.count, 'en-US')}
                </td>
                <td className='py-2 text-right tabular-nums'>
                  {formatQuota(item.quota)} {catalogCurrency}
                </td>
              </tr>
            ))}
          </tbody>
          <tfoot>
            <tr>
              <th className='py-3 text-left font-semibold'>Total</th>
              <td className='py-3 text-right font-semibold tabular-nums'>
                {formatNumber(totals.tokens, 'en-US')}
              </td>
              <td className='py-3 text-right font-semibold tabular-nums'>
                {formatNumber(totals.count, 'en-US')}
              </td>
              <td className='py-3 text-right font-semibold tabular-nums'>
                {formatQuota(totals.quota)} {catalogCurrency}
              </td>
            </tr>
          </tfoot>
        </table>

        <p className='mt-8 text-xs leading-5 text-neutral-500'>
          Model usage for reconciliation. This statement is not an invoice.
        </p>
      </article>
    </Dialog>
  )
}
