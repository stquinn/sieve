// @ts-check
import { test, expect } from './fixtures.js'

test('a fence Sieve cannot read as its block shows as text, and survives an edit beside it', async ({ app, library, open, page, sidebar }) => {
  const uuid = library.note({ name: 'Incident', text: 'Before the log.\n\n```log\n2026-01-01 INFO hello\n```\n\nAfter the log.\n' })
  const parts = ['Before the log.', '2026-01-01 INFO hello', 'After the log.']
  await open()
  await sidebar.row('Incident').click()
  for (const part of parts) await expect(page.getByText(part)).toBeVisible()

  await page.getByText('After the log.').click()
  await page.keyboard.press('End')
  await page.keyboard.type(' And more.')
  await expect(page.getByText('After the log. And more.')).toBeVisible()
  await expect(page.getByText('Unsaved')).toBeVisible()
  await expect(async () => {
    await library.call('Editor', 'Flush', uuid)
    await expect(page.getByText('Saved', { exact: true })).toBeVisible({ timeout: 250 })
  }).toPass()

  await app.stop()
  await open()
  for (const part of [...parts, 'And more.']) await expect(page.getByText(part)).toBeVisible()
})
