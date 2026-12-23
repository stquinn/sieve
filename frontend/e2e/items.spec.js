// @ts-check
import { test, expect } from './fixtures.js'

test.describe('Chats', () => {
  test('says there are none', async ({ open, sidebar }) => {
    await open()
    await sidebar.row('Chats').click()
    await expect(sidebar.root.getByText('No chats yet')).toBeVisible()
  })

  test('are grouped by the day they last changed, newest first', async ({ library, open, sidebar }) => {
    const at = (/** @type {number} */ days, /** @type {number} */ hour) => {
      const now = new Date()
      return new Date(now.getFullYear(), now.getMonth(), now.getDate() - days, hour)
    }
    const dated = { 'Long ago': at(40, 9), 'Last week': at(8, 9), 'Yesterday noon': at(1, 12), 'Yesterday evening': at(1, 20) }
    for (const [name, when] of Object.entries(dated)) await library.changedAt(library.chat({ name }), when)
    await open()
    await library.call('Workspace', 'NewContainer', 'chat').then(({ uuid }) => library.call('Workspace', 'Rename', uuid, 'Just now'))
    await sidebar.row('Chats').click()

    await expect(sidebar.row('Just now')).toBeVisible()
    const names = ['Just now', 'Yesterday evening', 'Yesterday noon', 'Last week', 'Long ago']
    expect(await sidebar.order(...[...names].reverse())).toEqual(names)
    await expect(sidebar.root.getByRole('heading', { level: 3 })).toHaveText(['Today', 'Yesterday', 'Earlier'])
    await expect(sidebar.row('Yesterday noon')).toContainText(at(1, 12).toLocaleDateString('en-GB', { weekday: 'short' }))
    await expect(sidebar.row('Long ago')).toContainText(String(at(40, 9).getDate()))
  })

  test('open in a tab, and show what happens to them elsewhere', async ({ library, open, sidebar }) => {
    const uuid = library.chat({ name: 'Talk' })
    await open()
    await sidebar.row('Chats').click()
    await sidebar.row('Talk').click()
    await expect(sidebar.activeTab).toContainText('Talk')
    await expect(sidebar.active('Talk')).toHaveCount(1)
    await library.call('Workspace', 'Rename', uuid, 'Talk, renamed')
    await expect(sidebar.row('Talk, renamed')).toBeVisible()
    await expect(sidebar.activeTab).toContainText('Talk, renamed')
    await library.call('Workspace', 'Delete', uuid)
    await expect(sidebar.root.getByText('No chats yet')).toBeVisible()
  })
})

test.describe('Buffers', () => {
  test('are counted while closed, and say there are none', async ({ open, sidebar }) => {
    await open()
    await expect(sidebar.row('Buffers')).toContainText('0')
    await sidebar.row('Buffers').click()
    await expect(sidebar.root.getByText('No buffers')).toBeVisible()
    await sidebar.root.getByRole('button', { name: /New Note/ }).click()
    await expect(sidebar.row('Buffers')).toContainText('1')
    await expect(sidebar.root.getByText('No buffers')).toHaveCount(0)
  })

  test('stand oldest first, and stay where they are when edited', async ({ library, open, sidebar }) => {
    const names = ['Oldest', 'Middle', 'Newest']
    const [oldest] = names.map((name) => library.buffer({ name }))
    await open()
    await sidebar.row('Buffers').click()
    await expect(sidebar.row('Newest')).toBeVisible()
    expect(await sidebar.order('Newest', 'Middle', 'Oldest')).toEqual(names)
    await library.call('Workspace', 'Rename', oldest, 'Oldest, edited')
    await expect(sidebar.row('Oldest, edited')).toBeVisible()
    expect(await sidebar.order('Newest', 'Middle', 'Oldest, edited')).toEqual(['Oldest, edited', 'Middle', 'Newest'])
  })

  test('are not dragged into a folder', async ({ library, open, sidebar }) => {
    library.buffer({ name: 'Unfiled' })
    library.folder('Folder')
    await open()
    await sidebar.row('Buffers').click()
    await sidebar.row('Unfiled').dragTo(sidebar.row('Folder'))
    await sidebar.row('Folder').click()
    await expect(sidebar.row('Unfiled')).toHaveCount(1)
    await expect(sidebar.row('Buffers')).toContainText('1')
  })
})
