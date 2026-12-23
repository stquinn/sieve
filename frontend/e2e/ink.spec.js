// @ts-check
import { test as base, expect } from './fixtures.js'
import { Tablet } from './tablet.js'

const test = base.extend(/** @type {any} */ ({
  tablet: async (/** @type {any} */ { app }, /** @type {any} */ use) => {
    const tablet = await Tablet.pairedWith(app)
    await use(tablet)
    await tablet.stop()
  },
}))

test('Notebooks stands first, and lists what the tablet shares', async (/** @type {any} */ { tablet, open, sidebar }) => {
  await tablet.serve({ title: 'Field notes', pages: 3 })
  await open()
  expect(await sidebar.order('Chats', 'Buffers', 'Notebooks')).toEqual(['Notebooks', 'Chats', 'Buffers'])
  await expect(sidebar.row('Diary')).toHaveCount(0)
  await sidebar.row('Notebooks').click()
  await expect(sidebar.row('Field notes')).toContainText('3 pages')
  await sidebar.row('Field notes').click()
  await expect(sidebar.activeTab).toContainText('Field notes')
  await expect(sidebar.active('Field notes')).toHaveCount(1)
})

test('a notebook the tablet still has is not deleted, and says why', async (/** @type {any} */ { tablet, open, sidebar }) => {
  await tablet.serve({ title: 'Field notes' })
  await open()
  await sidebar.row('Notebooks').click()
  await expect(sidebar.row('Field notes')).toBeVisible()
  const menu = await sidebar.menu('Field notes')
  await expect(menu.items).toHaveText([/^Open$/, 'Open on device', 'Resync', 'Refresh name and summary', 'Rename...', 'Show in Files', /^Delete Notebook\.\.\./])
  await expect(menu.item('Delete Notebook...')).toBeDisabled()
  await expect(menu.item('Delete Notebook...')).toContainText('The tablet still has this notebook. Delete it there, or stop sharing it, first.')
})

test('a notebook gone from the tablet says so, and can be deleted', async (/** @type {any} */ { tablet, open, sidebar }) => {
  await tablet.serve({ title: 'Field notes' })
  await open()
  await sidebar.row('Notebooks').click()
  await expect(sidebar.row('Field notes')).toBeVisible()
  await expect(sidebar.row('Field notes')).not.toContainText('not on tablet')
  await tablet.serve({ notebook: 1, title: 'Another' })
  await expect(sidebar.row('Another')).toBeVisible({ timeout: 15_000 })
  await expect(sidebar.row('Field notes')).toContainText('not on tablet')

  await (await sidebar.menu('Field notes')).choose('Delete Notebook...')
  await expect(sidebar.dialog).toContainText('this copy is the last one and cannot be recovered')
  await sidebar.dialog.getByRole('button', { name: 'Delete' }).click()
  await expect(sidebar.row('Field notes')).toHaveCount(0)
  await expect(sidebar.row('Another')).toBeVisible()
})

test('a notebook is renamed by hand', async (/** @type {any} */ { tablet, open, sidebar, page }) => {
  await tablet.serve({ title: 'Field notes' })
  await open()
  await sidebar.row('Notebooks').click()
  await (await sidebar.menu('Field notes')).choose('Rename...')
  await expect(sidebar.dialog.getByRole('heading')).toHaveText('Rename Notebook')
  await sidebar.dialog.getByRole('textbox').fill('My own name')
  await page.keyboard.press('Enter')
  await expect(sidebar.row('My own name')).toBeVisible()
})

test('a notebook with records of a newer Sieve says one is needed', async (/** @type {any} */ { tablet, open, sidebar }) => {
  await tablet.serve({ title: 'From the future', newer: true })
  await open()
  await sidebar.row('Notebooks').click()
  await expect(sidebar.root.getByText('needs a newer Sieve')).toBeVisible()
})

test('the live row names the notebook being written in, and opens it', async (/** @type {any} */ { tablet, open, sidebar }) => {
  await tablet.serve({ title: 'Field notes', live: true })
  await open()
  await expect(sidebar.root.getByTitle('The tablet is writing')).toBeVisible()
  await sidebar.row('Notebooks').click()
  const live = sidebar.row('Live · Scripted tablet')
  await expect(live).toContainText('Field notes')
  await live.click()
  await expect(sidebar.activeTab).toContainText('Live')
})

test('the Diary follows Notebooks, opens today, and lists its months', async (/** @type {any} */ { tablet, open, sidebar }) => {
  const now = new Date()
  const month = now.toLocaleDateString('en-GB', { month: 'long', year: 'numeric' })
  await tablet.serve({ title: month, diary: `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}` })
  await open()
  const today = sidebar.root.getByTitle("Diary: open today's page")
  await expect(today).toBeVisible()
  expect(await sidebar.order('Chats', 'Diary', 'Notebooks')).toEqual(['Notebooks', 'Diary', 'Chats'])
  await sidebar.row('Notebooks').click()
  await expect(sidebar.root.getByText('No synced notebooks yet')).toBeVisible()
  await today.click()
  await expect(sidebar.activeTab).toContainText(month)
  await sidebar.root.getByTitle('Expand the Diary').click()
  await expect(sidebar.row(month)).toContainText('2 pages')
  await expect((await sidebar.menu(month)).item('Rename...')).toHaveCount(0)
})

test('the panel shows a notebook: what its tablet says of it, and that it is not described', async (/** @type {any} */ { tablet, open, sidebar, panel }) => {
  await tablet.serve({ title: 'Field notes', pages: 3 })
  await open()
  await panel.show()
  await sidebar.row('Notebooks').click()
  await sidebar.row('Field notes').click()
  await expect(panel.fact('Name')).toHaveText('Field notes')
  await expect(panel.fact('Pages')).toHaveText('3')
  await expect(panel.fact('Described as of')).toHaveText('not yet named')
  await expect(panel.tab('History')).toHaveCount(0)
  await expect(panel.button('Refresh name and summary')).toBeEnabled()
})
