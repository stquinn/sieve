// @ts-check
import { test, expect } from './fixtures.js'

test('Settings opens on the tab last shown, and a save closes it and lasts past a restart', async ({ app, open, page, sidebar }) => {
  await open()
  await sidebar.settings.click()
  await expect(sidebar.dialog.getByRole('heading', { name: 'AI Configuration' })).toBeVisible()
  await sidebar.dialog.getByRole('tab', { name: 'Editor', exact: true }).click()
  await sidebar.dialog.getByLabel('Max History Versions').fill('77')
  await sidebar.dialog.getByRole('tab', { name: 'Chats', exact: true }).click()
  await sidebar.dialog.getByLabel('Name a chat again after (seconds)').fill('90')
  await expect(sidebar.dialog.getByRole('tab', { selected: true })).toHaveText('Chats')
  await page.screenshot({ path: test.info().outputPath('settings-dialog.png'), animations: 'disabled' })
  await sidebar.dialog.getByRole('button', { name: 'Save Changes' }).click()
  await expect(sidebar.dialog).toHaveCount(0)

  await app.stop()
  await open()
  await sidebar.settings.click()
  await expect(sidebar.dialog.getByLabel('Name a chat again after (seconds)')).toHaveValue('90')
  await sidebar.dialog.getByRole('tab', { name: 'Editor', exact: true }).click()
  await expect(sidebar.dialog.getByLabel('Max History Versions')).toHaveValue('77')
})

test('Cancel closes Settings and keeps nothing typed', async ({ open, sidebar }) => {
  await open()
  await sidebar.settings.click()
  await sidebar.dialog.getByLabel('Model Override (Optional)').fill('never-saved')
  await sidebar.dialog.getByRole('button', { name: 'Cancel' }).click()
  await expect(sidebar.dialog).toHaveCount(0)
  await sidebar.settings.click()
  await expect(sidebar.dialog.getByLabel('Model Override (Optional)')).toHaveValue('')
})

test('Enter in a field saves Settings and closes it', async ({ open, sidebar }) => {
  await open()
  await sidebar.settings.click()
  await sidebar.dialog.getByLabel('Model Override (Optional)').fill('enter-saved')
  await sidebar.dialog.getByLabel('Model Override (Optional)').press('Enter')
  await expect(sidebar.dialog).toHaveCount(0)
  await sidebar.settings.click()
  await expect(sidebar.dialog.getByLabel('Model Override (Optional)')).toHaveValue('enter-saved')
})
