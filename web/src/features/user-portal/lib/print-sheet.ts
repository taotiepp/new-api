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

export function printPortalSheet(sheet: HTMLElement, title: string) {
  const iframe = document.createElement('iframe')
  iframe.setAttribute('aria-hidden', 'true')
  iframe.style.position = 'fixed'
  iframe.style.right = '0'
  iframe.style.bottom = '0'
  iframe.style.width = '0'
  iframe.style.height = '0'
  iframe.style.border = '0'
  document.body.appendChild(iframe)
  const doc = iframe.contentDocument
  if (!doc) {
    iframe.remove()
    return
  }

  const headMarkup = [
    ...document.querySelectorAll('style, link[rel="stylesheet"]'),
  ]
    .map((node) => node.outerHTML)
    .join('\n')
  doc.open()
  doc.write(
    `<!DOCTYPE html><html><head><meta charset="utf-8"><title>${title}</title>${headMarkup}<style>
      html, body { margin: 0; background: #fff; color: #171717; color-scheme: light; }
      body { padding: 16mm; }
      @page { margin: 12mm; }
    </style></head><body></body></html>`
  )
  doc.close()

  const clone = sheet.cloneNode(true) as HTMLElement
  clone.style.maxWidth = 'none'
  clone.style.margin = '0'
  clone.style.padding = '0'
  clone.style.background = '#fff'
  clone.style.color = '#171717'
  doc.body.appendChild(clone)

  let printed = false
  const runPrint = () => {
    if (printed) return
    printed = true
    iframe.contentWindow?.focus()
    iframe.contentWindow?.print()
    window.setTimeout(() => iframe.remove(), 800)
  }

  const links = [...doc.querySelectorAll('link[rel="stylesheet"]')]
  if (links.length === 0) {
    window.setTimeout(runPrint, 50)
    return
  }
  let remaining = links.length
  const markDone = () => {
    remaining -= 1
    if (remaining <= 0) runPrint()
  }
  for (const link of links) {
    link.addEventListener('load', markDone)
    link.addEventListener('error', markDone)
  }
  window.setTimeout(runPrint, 1200)
}
