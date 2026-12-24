// @ts-check
import { test, expect } from './fixtures.js'

test.beforeEach(async ({ library, open, sidebar }) => {
  library.note({ folder: 'Kitchen', name: 'Marmalade', text: 'Oranges and sugar.', summary: 'How to preserve citrus', tags: ['breakfast'] })
  library.note({ name: 'Orchard', text: Array.from({ length: 80 }, (_, i) => `Row ${i} of trees.`).join('\n\n') + '\n\nThe quince stands alone.' })
  library.buffer({ name: 'Marmite', text: 'Yeast.' })
  library.chat({ name: 'Marmoset facts' })
  await open()
  await sidebar.root.getByRole('button', { name: /Search Library/ }).click()
  await expect(sidebar.search).toBeFocused()
  await expect(sidebar.root.getByText('Enter a query to search the library')).toBeVisible()
})

test('finds every kind, says where it matched, and says when nothing did', async ({ sidebar }) => {
  await sidebar.search.fill('Marm')
  for (const name of ['Marmalade', 'Marmite', 'Marmoset facts']) await expect(sidebar.hit(name)).toContainText('Title')
  await expect(sidebar.hit('Orchard')).toHaveCount(0)
  for (const [query, name, badge] of [['citrus', 'Marmalade', 'Summary'], ['breakfast', 'Marmalade', 'Tag'], ['quince', 'Orchard', 'Content']]) {
    await sidebar.search.fill(query)
    await expect(sidebar.hit(name)).toContainText(badge)
  }
  await sidebar.search.fill('zeppelin')
  await expect(sidebar.root.getByText('No results found for "zeppelin"')).toBeVisible()
})

test('is worked by the keyboard, and Escape goes back to the tree', async ({ sidebar, page }) => {
  await sidebar.search.fill('Marm')
  await expect(sidebar.hit('Marmite')).toBeVisible()
  const selected = sidebar.root.locator('[data-container][aria-selected="true"]')
  await expect(selected).toHaveCount(0)
  await page.keyboard.press('ArrowDown')
  const first = await selected.innerText()
  await page.keyboard.press('ArrowDown')
  expect(await selected.innerText()).not.toBe(first)
  await page.keyboard.press('ArrowUp')
  expect(await selected.innerText()).toBe(first)
  await page.keyboard.press('Enter')
  await expect(sidebar.activeTab).toContainText(first.split('\n')[0])
  await expect(sidebar.search).toBeVisible()

  await expect(sidebar.search).not.toBeFocused()
  await sidebar.search.focus()
  await page.keyboard.press('Escape')
  await expect(sidebar.search).toHaveCount(0)
  await expect(sidebar.row('Kitchen')).toBeVisible()
})

test('keeps its query and its place when the library changes under it', async ({ library, sidebar, page }) => {
  await sidebar.search.fill('Marm')
  await expect(sidebar.hit('Marmite')).toBeVisible()
  await page.keyboard.press('ArrowDown')
  const selected = sidebar.root.locator('[data-container][aria-selected="true"]')
  const before = (await selected.innerText()).split('\n')[0]
  library.note({ name: 'Marmoreal' })
  await expect(sidebar.hit('Marmoreal')).toBeVisible()
  await expect(sidebar.search).toHaveValue('Marm')
  await expect(selected).toContainText(before)
})

test('opens a content match at the words found', async ({ sidebar, page }) => {
  await sidebar.search.fill('quince')
  await sidebar.hit('Orchard').click()
  await expect(sidebar.activeTab).toContainText('Orchard')
  await expect(page.getByText('The quince stands alone.').last()).toBeInViewport()
})
