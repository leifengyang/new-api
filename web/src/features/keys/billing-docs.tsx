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
import { Link } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { SectionPageLayout } from '@/components/layout'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

export function BillingDocs() {
  const { t } = useTranslation()
  const base = `${window.location.origin}/v1/billing`
  const endpoints = [
    [
      'balance',
      t('Balance'),
      'token ? account ? subscriptions ? remaining_quota ? remaining_usd ? remaining_display ? unlimited',
    ],
    [
      'requests/{request_id}',
      t('Request cost'),
      'request_id ? status ? model ? stream ? usage ? cost ? billing_source ? created_at ? updated_at',
    ],
    [
      'tasks/{task_id}',
      t('Task cost'),
      'task_id ? request_id ? status ? precharged_usd ? refunded_usd ? cost',
    ],
    ['usage', t('Usage details'), 'items[] ? page ? page_size ? total'],
    [
      'summary',
      t('Usage summary'),
      'total_requests ? pending_requests ? total_tokens ? total_cost_usd ? total_refund_usd ? net_cost_usd ? models[]',
    ],
  ]
  const examples = {
    cURL: `curl -fsS -H "Authorization: Bearer $API_KEY" "${base}/requests/$REQUEST_ID"`,
    Python: `import os, requests
headers = {"Authorization": "Bearer " + os.environ["API_KEY"]}
request_id = os.environ["REQUEST_ID"]
r = requests.get(f"${base}/requests/{request_id}", headers=headers, timeout=10)
r.raise_for_status()
entry = r.json()["data"]
if entry["status"] != "pending":
    print(entry["request_id"], entry["cost"]["quota"])`,
    JavaScript: `const { API_KEY, REQUEST_ID } = process.env
const response = await fetch('${base}/requests/' + encodeURIComponent(REQUEST_ID), {
  headers: { Authorization: 'Bearer ' + API_KEY }
})
if (!response.ok) throw new Error(String(response.status))
const { data } = await response.json()
if (data.status !== 'pending') console.log(data.request_id, data.cost.quota)`,
    JSON: JSON.stringify(
      {
        success: true,
        data: {
          request_id: 'req_example',
          status: 'completed',
          model: 'example',
          stream: true,
          billing_source: 'wallet',
          usage: { input_tokens: 1200, output_tokens: 800, total_tokens: 2000 },
          cost: {
            quota: 6250,
            usd: '0.0125',
            display: '0.0875',
            currency: 'CNY',
          },
        },
      },
      null,
      2
    ),
  }
  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Billing API')} V1.0</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Link to='/keys' className='text-sm underline'>
          {t('API Keys')}
        </Link>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='mx-auto max-w-4xl space-y-6 pb-10 text-sm leading-relaxed'>
          <section className='space-y-2'>
            <h2 className='text-base font-semibold'>{t('Quick start')}</h2>
            <p>
              {t(
                'Enable Billing API in the key settings after administrator approval. Keep keys on your server.'
              )}
            </p>
            <code className='bg-muted block rounded-lg p-3 break-all'>
              Authorization: Bearer sk-...
            </code>
            <p>
              {t(
                'Save X-Oneapi-Request-Id from the response headers. After the last SSE event or normal response, query the request cost. For asynchronous jobs use task_id.'
              )}
            </p>
          </section>
          <section className='divide-y rounded-xl border'>
            {endpoints.map(([path, title, fields]) => (
              <div
                key={path}
                className='flex flex-wrap items-center gap-3 px-4 py-2'
              >
                <span className='text-primary font-mono text-xs font-semibold'>
                  GET
                </span>
                <code className='min-w-0 break-all'>/v1/billing/{path}</code>
                <span className='text-muted-foreground ms-auto'>{title}</span>
                <CopyButton value={`${base}/${path}`} />
                <code className='text-muted-foreground w-full pb-1 text-xs leading-5 break-words'>
                  {fields}
                </code>
              </div>
            ))}
          </section>
          <p>
            {t('Unix seconds, inclusive. The default window ends now.')}{' '}
            <code className='break-all'>
              start_time, end_time, model, status, request_id
            </code>{' '}
            · <code>usage: page=1, page_size=20</code>
          </p>
          <Tabs defaultValue='cURL'>
            <TabsList>
              {Object.keys(examples).map((k) => (
                <TabsTrigger key={k} value={k}>
                  {k}
                </TabsTrigger>
              ))}
            </TabsList>
            {Object.entries(examples).map(([k, code]) => (
              <TabsContent key={k} value={k} className='relative min-w-0'>
                <CopyButton className='absolute end-2 top-2' value={code} />
                <pre className='bg-muted overflow-auto rounded-xl p-4 pe-12 text-xs leading-6'>
                  <code>{code}</code>
                </pre>
              </TabsContent>
            ))}
          </Tabs>
          <section className='space-y-3 rounded-xl border p-4'>
            <h2 className='font-semibold'>{t('Settlement')}</h2>
            <p>
              <code>pending</code> ·{' '}
              {t(
                'Cost is unknown. Retry with backoff; never treat missing data as zero.'
              )}
            </p>
            <p>
              <code>completed / failed / refunded / partial_refunded</code> ·{' '}
              {t(
                'Use cost.quota or decimal cost.usd. Store net cost by request_id and apply only the difference on refunds.'
              )}
            </p>
            <p>
              <code>400</code> {t('Invalid parameters')} · <code>401</code>{' '}
              {t('Invalid API key')} · <code>403</code> {t('Access denied')} ·{' '}
              <code>404</code> {t('Not found')} · <code>429</code>{' '}
              {t('Too many requests')} · <code>503</code>{' '}
              {t('Service unavailable')}
            </p>
          </section>
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
