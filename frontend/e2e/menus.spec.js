// @ts-check
import { test, expect } from './fixtures.js'

const NOTE = ['Smart File', 'Smart Metadata', 'Mark as Keep', 'Mark as Trash', 'Rename...', 'Show in Files', 'Delete Note...']

test('each kind of row offers its own actions', async ({ library, open, sidebar, page }) => {
  library.note({ name: 'A note' })
  library.folder('A folder')
  library.chat({ name: 'A chat' })
  library.buffer({ name: 'A buffer' })
  await open()
  await sidebar.row('Chats').click()
  await sidebar.row('Buffers').click()
  for (const [name, offered] of Object.entries({
    'A note': NOTE,
    'A buffer': NOTE,
    'A folder': ['Rename...', 'Show in Files', 'Delete Folder...'],
    'Chats': ['New Chat'],
    'A chat': ['Open', 'Name now', 'Rename...', 'Delete Chat...'],
  })) {
    const menu = await sidebar.menu(name)
    await expect(menu.items, name).toHaveText(offered)
    await page.keyboard.press('Escape')
  }
})

test('a note marked as trash shows it until the mark is cleared', async ({ library, open, sidebar }) => {
  library.note({ name: 'Doubtful' })
  await open()
  expect(await sidebar.trashed('Doubtful')).toBe(false)
  await (await sidebar.menu('Doubtful')).choose('Mark as Trash')
  await expect.poll(() => sidebar.trashed('Doubtful')).toBe(true)
  await (await sidebar.menu('Doubtful')).choose('Clear Intent')
  await expect.poll(() => sidebar.trashed('Doubtful')).toBe(false)
})

test('New Chat on the Chats item opens a chat', async ({ open, sidebar }) => {
  await open()
  await (await sidebar.menu('Chats')).choose('New Chat')
  await expect(sidebar.activeTab).toContainText('CHAT')
})

test.describe('Rename', () => {
  for (const [kind, title] of /** @type {const} */ ([['note', 'Rename Note'], ['folder', 'Rename Folder'], ['chat', 'Rename Chat']])) {
    test(`renames a ${kind}, offering its name to type over`, async ({ library, open, sidebar, page }) => {
      if (kind === 'folder') library.folder('Before')
      else library[kind]({ name: 'Before' })
      await open()
      if (kind === 'chat') await sidebar.row('Chats').click()

      await (await sidebar.menu('Before')).choose('Rename...')
      await expect(sidebar.dialog.getByRole('heading')).toHaveText(title)
      await expect(sidebar.dialog.getByRole('textbox')).toBeFocused()
      await expect(sidebar.dialog.getByRole('textbox')).toHaveValue('Before')
      await sidebar.dialog.getByRole('button', { name: 'Cancel' }).click()
      await expect(sidebar.dialog).toHaveCount(0)
      await expect(sidebar.row('Before')).toBeVisible()

      await (await sidebar.menu('Before')).choose('Rename...')
      await sidebar.dialog.getByRole('textbox').fill('After')
      await page.keyboard.press('Enter')
      await expect(sidebar.dialog).toHaveCount(0)
      await expect(sidebar.row('After')).toBeVisible()
      await expect(sidebar.row('Before')).toHaveCount(0)
    })
  }
})

test('Create Folder makes a folder', async ({ open, sidebar }) => {
  await open()
  await sidebar.root.getByRole('button', { name: 'Create Folder' }).click()
  await expect(sidebar.dialog.getByRole('heading')).toHaveText('Create New Folder')
  await expect(sidebar.dialog.getByRole('textbox')).toBeFocused()
  await sidebar.dialog.getByRole('textbox').fill('Fresh')
  await sidebar.dialog.getByRole('button', { name: 'Create' }).click()
  await expect(sidebar.dialog).toHaveCount(0)
  await expect(sidebar.row('Fresh')).toBeVisible()
})

test('Create Folder refuses a blank name, and says why', async ({ open, sidebar, page }) => {
  await open()
  await sidebar.root.getByRole('button', { name: 'Create Folder' }).click()
  await sidebar.dialog.getByRole('button', { name: 'Create' }).click()
  await expect(page.getByText('A name cannot be blank.')).toBeVisible()
})

test.describe('Delete', () => {
  for (const [kind, asks] of /** @type {const} */ ([
    ['note', 'Are you sure you want to delete Doomed? This cannot be undone.'],
    ['chat', 'This deletes Doomed: every question and answer in it, and the files it keeps. This cannot be undone.'],
  ])) {
    test(`asks before deleting a ${kind}, and closes its tab`, async ({ library, open, sidebar }) => {
      library[kind]({ name: 'Doomed' })
      await open()
      if (kind === 'chat') await sidebar.row('Chats').click()
      await sidebar.row('Doomed').click()
      await expect(sidebar.tab('Doomed')).toBeVisible()
      const choice = kind === 'chat' ? 'Delete Chat...' : 'Delete Note...'

      await (await sidebar.menu('Doomed')).choose(choice)
      await expect(sidebar.dialog).toContainText(asks)
      await sidebar.dialog.getByRole('button', { name: 'Cancel' }).click()
      await expect(sidebar.row('Doomed')).toBeVisible()

      await (await sidebar.menu('Doomed')).choose(choice)
      await sidebar.dialog.getByRole('button', { name: 'Delete' }).click()
      await expect(sidebar.dialog).toHaveCount(0)
      await expect(sidebar.row('Doomed')).toHaveCount(0)
      await expect(sidebar.tab('Doomed')).toHaveCount(0)
    })
  }

  test('an empty folder goes when asked once', async ({ library, open, sidebar }) => {
    library.folder('Hollow')
    await open()
    await (await sidebar.menu('Hollow')).choose('Delete Folder...')
    await expect(sidebar.dialog).toContainText('Are you sure you want to delete Hollow? It is empty.')
    await sidebar.dialog.getByRole('button', { name: 'Delete' }).click()
    await expect(sidebar.row('Hollow')).toHaveCount(0)
  })

  test('a folder that holds notes asks for its name, and closes their tabs', async ({ library, open, sidebar, page }) => {
    library.note({ folder: 'Full', name: 'Open one' })
    library.note({ folder: 'Full/Inner', name: 'Deep one' })
    library.note({ name: 'Bystander' })
    await open()
    await sidebar.row('Full').click()
    await sidebar.row('Open one').click()
    await sidebar.row('Bystander').click()
    await expect(sidebar.tab('Bystander')).toBeVisible()

    await (await sidebar.menu('Full')).choose('Delete Folder...')
    await expect(sidebar.dialog).toContainText('also deletes 2 notes and 1 sub-folder inside it')
    const confirm = sidebar.dialog.getByRole('button', { name: 'Delete everything' })
    const name = sidebar.dialog.getByRole('textbox')
    await expect(confirm).toBeDisabled()
    await name.fill('Ful')
    await page.keyboard.press('Enter')
    await expect(confirm).toBeDisabled()
    await expect(sidebar.dialog).toBeVisible()
    await name.fill('Full')
    await confirm.click()

    await expect(sidebar.row('Full')).toHaveCount(0)
    await expect(sidebar.tab('Open one')).toHaveCount(0)
    await expect(sidebar.tab('Bystander')).toBeVisible()
  })
})
