// @ts-check
import { test, expect } from './fixtures.js'

test('an empty library says so, between Chats and Buffers', async ({ open, sidebar }) => {
  await open()
  await expect(sidebar.root.getByText('No filed documents yet')).toBeVisible()
  expect(await sidebar.order('Buffers', 'Chats')).toEqual(['Chats', 'Buffers'])
  await expect(sidebar.row('Notebooks')).toHaveCount(0)
  await expect(sidebar.row('Diary')).toHaveCount(0)
})

test('the tree stands between Chats and Buffers, notes and folders in the order they were made', async ({ library, open, sidebar }) => {
  library.note({ name: 'Yankee' })
  library.folder('Zulu')
  library.note({ name: 'Bravo' })
  library.folder('Alpha')
  await open()
  const order = ['Chats', 'Yankee', 'Zulu', 'Bravo', 'Alpha', 'Buffers']
  expect(await sidebar.order(...[...order].sort())).toEqual(order)
})

test('folders open and close, nest, and are remembered after a restart', async ({ app, library, open, sidebar }) => {
  library.note({ folder: 'Projects', name: 'Roadmap' })
  library.note({ folder: 'Projects/Go', name: 'Generics' })
  await open()
  await expect(sidebar.row('Projects')).toBeVisible()
  await expect(sidebar.row('Roadmap')).toHaveCount(0)

  await sidebar.row('Projects').click()
  await expect(sidebar.row('Roadmap')).toBeVisible()
  await expect(sidebar.row('Generics')).toHaveCount(0)
  await sidebar.row('Go').click()
  await expect(sidebar.row('Generics')).toBeVisible()

  await app.stop()
  await open()
  await expect(sidebar.row('Generics')).toBeVisible()

  await sidebar.row('Projects').click()
  await expect(sidebar.row('Roadmap')).toHaveCount(0)
  await expect(sidebar.row('Generics')).toHaveCount(0)
})

test('a click opens a note, and the row marked follows the active tab', async ({ library, open, sidebar }) => {
  library.note({ name: 'First' })
  library.note({ name: 'Second' })
  await open()
  await sidebar.row('First').click()
  await expect(sidebar.activeTab).toContainText('First')
  await expect(sidebar.active('First')).toHaveCount(1)
  await sidebar.row('Second').click()
  await expect(sidebar.activeTab).toContainText('Second')
  await expect(sidebar.active('Second')).toHaveCount(1)
  await expect(sidebar.active('First')).toHaveCount(0)
  await sidebar.tab('First').click()
  await expect(sidebar.active('First')).toHaveCount(1)
  await expect(sidebar.active('Second')).toHaveCount(0)
})

test('a note dragged to another folder is filed there, and dropped on its own stays', async ({ library, open, sidebar }) => {
  library.note({ folder: 'From', name: 'Traveller' })
  library.folder('To')
  await open()
  await sidebar.row('From').click()
  await sidebar.row('Traveller').dragTo(sidebar.row('From'))
  await sidebar.row('Traveller').dragTo(sidebar.row('To'))
  await expect(sidebar.row('Traveller')).toHaveCount(0)
  await sidebar.row('To').click()
  await expect(sidebar.row('Traveller')).toHaveCount(1)
  await sidebar.row('From').click()
  await expect(sidebar.row('Traveller')).toHaveCount(1)
})

test('what is made, renamed or deleted elsewhere shows without a click, where the reader had scrolled', async ({ library, open, sidebar }) => {
  for (let i = 10; i < 50; i++) library.note({ name: `Note ${i}` })
  const doomed = library.note({ name: 'Note 98' })
  await open()
  await sidebar.scrollTo(300)

  const late = library.note({ name: 'Note 99' })
  await expect(sidebar.row('Note 99')).toHaveCount(1)
  await library.call('Workspace', 'Rename', late, 'Renamed elsewhere')
  await expect(sidebar.row('Renamed elsewhere')).toHaveCount(1)
  await library.call('Workspace', 'Delete', doomed)
  await expect(sidebar.row('Note 98')).toHaveCount(0)
  await expect.poll(() => sidebar.scrolled()).toBe(300)
})

test('the open tab\'s row is scrolled to at startup, unless a collapsed folder holds it', async ({ app, library, open, sidebar }) => {
  for (let i = 10; i < 60; i++) library.note({ name: `Note ${i}` })
  library.note({ folder: 'Closed', name: 'Hidden' })
  await open()
  await sidebar.row('Note 59').click()
  await expect(sidebar.activeTab).toContainText('Note 59')
  await app.stop()
  await open()
  await expect(sidebar.row('Note 59')).toBeInViewport()

  await sidebar.row('Closed').click()
  await sidebar.row('Hidden').click()
  await expect(sidebar.activeTab).toContainText('Hidden')
  await sidebar.row('Closed').click()
  await expect(sidebar.row('Hidden')).toHaveCount(0)
  await app.stop()
  await open()
  await expect(sidebar.active('Hidden')).toHaveCount(0)
  await expect(sidebar.row('Note 10')).toBeInViewport()
  expect(await sidebar.scrolled()).toBe(0)
})

test('a folder made elsewhere shows without a click', async ({ library, open, sidebar }) => {
  await open()
  await expect(sidebar.root.getByText('No filed documents yet')).toBeVisible()
  library.folder('A folder')
  await expect(sidebar.row('A folder')).toBeVisible()
})
