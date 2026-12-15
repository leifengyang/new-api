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
import { zodResolver } from '@hookform/resolvers/zod'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import {
  Form,
  FormField,
  FormItem,
  FormLabel,
  FormControl,
  FormMessage,
  FormDescription,
} from '@/components/ui/form'
import { Switch } from '@/components/ui/switch'

import { FormDirtyIndicator } from '../components/form-dirty-indicator'
import { FormNavigationGuard } from '../components/form-navigation-guard'
import {
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useSettingsForm } from '../hooks/use-settings-form'
import { useUpdateOption } from '../hooks/use-update-option'
import { SafeNumberInput } from '../utils/numeric-field'

const schema = z.object({
  BillingAPIEnabled: z.boolean(),
  BillingAPIRPM: z.number().int().min(1).max(10000),
  BillingAPIDays: z.number().int().min(1).max(366),
  BillingAPIPageSize: z.number().int().min(1).max(500),
})
type Values = z.infer<typeof schema>
export function BillingAPISection({
  defaultValues,
}: {
  defaultValues: Values
}) {
  const { t } = useTranslation()
  const update = useUpdateOption()
  const { form, handleSubmit, handleReset, isDirty, isSubmitting } =
    useSettingsForm<Values>({
      defaultValues,
      resolver: zodResolver(schema),
      onSubmit: async (_, changes) => {
        for (const [key, value] of Object.entries(changes)) {
          await update.mutateAsync({ key, value: String(value) })
        }
      },
    })
  const labels = {
    BillingAPIRPM: t('Requests per minute per account'),
    BillingAPIDays: t('Maximum query range (days)'),
    BillingAPIPageSize: t('Maximum page size'),
  }
  return (
    <SettingsSection title={t('Billing API')}>
      <FormNavigationGuard when={isDirty} />
      <Form {...form}>
        <SettingsForm onSubmit={handleSubmit}>
          <SettingsPageFormActions
            onSave={handleSubmit}
            onReset={handleReset}
            isSaving={isSubmitting}
            isResetDisabled={!isDirty}
          />
          <FormDirtyIndicator isDirty={isDirty} />
          <FormField
            control={form.control}
            name='BillingAPIEnabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Billing API')}</FormLabel>
                  <FormDescription>
                    {t(
                      'Record new charges for authorized users. Each key needs separate access.'
                    )}
                  </FormDescription>
                </SettingsSwitchContent>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
              </SettingsSwitchItem>
            )}
          />
          {(
            ['BillingAPIRPM', 'BillingAPIDays', 'BillingAPIPageSize'] as const
          ).map((name) => (
            <FormField
              key={name}
              name={name}
              control={form.control}
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{labels[name]}</FormLabel>
                  <FormControl>
                    <SafeNumberInput field={field} step='1' />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          ))}
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
