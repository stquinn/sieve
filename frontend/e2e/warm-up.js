// @ts-check
import { test, expect } from './fixtures.js'

// Drawing in software, the browser compiles each effect the first time it draws it, and keeps it on
// disk for every browser after. On a machine that has kept none, a first menu or dialog takes
// seconds, and many times that beside other tests. This draws them once, alone.
test('the browser has drawn the menu and the dialogs', async ({ library, open, sidebar, page }) => {
  test.setTimeout(180_000)
  library.note({ name: 'Warm-up' })
  await open()
  await (await sidebar.menu('Warm-up')).choose('Rename...')
  await sidebar.dialog.getByRole('textbox').fill('Warmed up')
  await page.keyboard.press('Enter')
  await expect(sidebar.row('Warmed up')).toBeVisible()
  await (await sidebar.menu('Warmed up')).choose('Delete')
  await sidebar.dialog.getByRole('button', { name: 'Delete' }).click()
  await expect(sidebar.row('Warmed up')).toHaveCount(0)
})
