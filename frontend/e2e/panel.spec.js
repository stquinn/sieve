// @ts-check
import { test, expect } from './fixtures.js'

/** A picture of one point. */
const PICTURE = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=='

test('shows the note open, and what changes of it elsewhere', async ({ library, open, sidebar, panel }) => {
  const uuid = library.note({ name: 'Roadmap', summary: 'Where it goes.', tags: ['plans', 'go'] })
  await open()
  await panel.show()
  await expect(panel.root).toContainText('No note selected')
  await sidebar.row('Roadmap').click()
  await expect(panel.fact('Display name')).toHaveText('Roadmap')
  await expect(panel.fact('Summary')).toHaveText('Where it goes.')
  await expect(panel.fact('Tags')).toHaveText('plansgo')
  await library.call('Workspace', 'Rename', uuid, 'Route')
  await expect(panel.fact('Display name')).toHaveText('Route')
})

test('restores a version, and stays on History', async ({ library, open, sidebar, panel, page }) => {
  const uuid = library.note({ name: 'Roadmap', text: 'As first written.' })
  await open()
  await panel.show()
  await sidebar.row('Roadmap').click()
  const written = panel.versions.filter({ hasText: 'Current' })
  await panel.tab('History').click()
  const first = await written.innerText()
  await page.getByText('As first written.').click()
  await page.keyboard.type('Then more. ')
  await expect(page.getByText('Then more.')).toBeVisible()
  // The editor hands over what is typed a moment later: what it has is saved until it has it all.
  await expect(async () => {
    await library.call('Editor', 'Flush', uuid)
    expect(await written.innerText()).not.toBe(first)
  }).toPass()

  await panel.versions.nth(1).getByRole('button', { name: 'Restore' }).click()
  await sidebar.dialog.getByRole('button', { name: 'Restore' }).click()
  await expect(page.getByText('Then more.')).toHaveCount(0)
  await expect(page.getByText('As first written.')).toBeVisible()
  await expect(written).toBeVisible()
})

test('a file is placed in the note, which then holds it, and one nothing holds is deleted', async ({ library, open, sidebar, panel }) => {
  library.note({ name: 'Roadmap', text: 'Words.', files: { 'kept.png': PICTURE, 'spare.png': PICTURE } })
  await open()
  await panel.show()
  await sidebar.row('Roadmap').click()
  await panel.tab('Assets').click()
  const kept = panel.file('kept.png'), spare = panel.file('spare.png')
  await expect(kept).toContainText('Unused')
  await kept.getByRole('button', { name: 'Insert' }).click()
  await expect(kept).not.toContainText('Unused')
  await expect(kept.getByRole('button', { name: 'Delete' })).toBeDisabled()

  await spare.getByRole('button', { name: 'Delete' }).click()
  await sidebar.dialog.getByRole('button', { name: 'Delete' }).click()
  await expect(spare).toHaveCount(0)
  await expect(kept).toBeVisible()
})

test('a chat is renamed from it, and offers no History', async ({ library, open, sidebar, panel }) => {
  library.chat({ name: 'Parsers' })
  await open()
  await panel.show()
  await sidebar.row('Chats').click()
  await sidebar.row('Parsers').click()
  await expect(panel.fact('Display name')).toHaveText('Parsers')
  await expect(panel.tab('History')).toHaveCount(0)
  await panel.button('Rename…').click()
  await sidebar.dialog.getByRole('textbox').fill('Grammars')
  await sidebar.dialog.getByRole('button', { name: 'Rename' }).click()
  await expect(panel.fact('Display name')).toHaveText('Grammars')
})
