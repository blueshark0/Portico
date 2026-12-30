import { beforeEach, expect, it, vi } from 'vitest'
import { useProviderDirectory } from '../src/components/Providers/useProviderDirectory'
import type { RouteProfile } from '../src/services/routing'
import type { TranslateFn } from '../src/types/i18n'

const save = vi.hoisted(() => vi.fn())
vi.mock('../src/services/routing', () => ({ saveRouteProfile: save }))
vi.mock('../src/utils/toast', () => ({ showToast: vi.fn() }))

const directoryWithNamesakes = () => {
  const directory = useProviderDirectory(((key: string) => key) as TranslateFn)
  directory.profiles.claude = {
    platform: 'claude',
    defaultProviderId: 'p1',
    providers: ['p1', 'p2'].map((id) => ({ id, name: 'Alpha', archived: false })),
  } as RouteProfile
  return directory
}

beforeEach(() => {
  save.mockReset().mockImplementation(async (profile: RouteProfile) => profile)
})

it('archives and restores only the selected provider and clears its archive timestamp', async () => {
  const directory = directoryWithNamesakes()
  const [current, other] = directory.filteredEntries.value
  directory.requestArchive(current)
  expect(directory.archiveState.open).toBe(false)
  directory.requestArchive(other)
  await expect(directory.confirmArchive()).resolves.toBe(true)
  expect(directory.archiveState).toEqual({ open: false, entryKey: '', busy: false })
  expect(directory.filteredEntries.value.map((entry) => entry.provider.id)).toEqual(['p1'])
  const [archived] = directory.archivedEntries.value
  expect(archived.provider).toMatchObject({ id: 'p2', archived: true, archivedAt: null })
  archived.provider.archivedAt = '2026-11-06T10:00:00Z'
  await expect(directory.restoreProvider(archived)).resolves.toBe(true)
  expect(directory.restoringKey.value).toBe('')
  expect(directory.filteredEntries.value[1].provider).toMatchObject({ id: 'p2', archived: false, archivedAt: null })
  expect(save).toHaveBeenCalledTimes(2)
})

it('rolls back a failed archive and rechecks the default before retrying', async () => {
  const directory = directoryWithNamesakes()
  directory.requestArchive(directory.filteredEntries.value[1])
  save.mockRejectedValueOnce(new Error('save failed'))
  await expect(directory.confirmArchive()).resolves.toBe(false)
  expect(directory.archivedEntries.value).toHaveLength(0)
  expect(directory.archiveState).toEqual({ open: true, entryKey: 'claude:p2', busy: false })
  directory.profiles.claude!.defaultProviderId = 'p2'
  await expect(directory.confirmArchive()).resolves.toBe(false)
  expect(directory.archiveState).toEqual({ open: false, entryKey: '', busy: false })
  expect(save).toHaveBeenCalledOnce()
})

it('keeps a separate mapping draft and clears all validation errors on resubmission', async () => {
  const directory = directoryWithNamesakes()
  const entry = directory.filteredEntries.value[1]
  entry.provider.apiKey = 'legacy'
  entry.provider.modelMappingSchemes = [{ name: 'Daily', mapping: { a: 'model', b: undefined } }]
  directory.openEdit(entry)
  const { form, errors } = directory.editorState
  expect(form.modelMappingSchemes[0].mapping).toEqual({ a: 'model', b: '' })
  form.modelMappingSchemes[0].mapping.a = 'edited'
  expect(entry.provider.modelMappingSchemes[0].mapping.a).toBe('model')

  Object.assign(form, { name: '', apiUrl: '', officialSite: 'invalid site', proxyMode: 'custom', proxyUrl: '' })
  form.apiKeys = [{ id: 'legacy', value: '', note: 'Team' }]
  await directory.submitEditor()
  expect(save).not.toHaveBeenCalled()
  expect(Object.values(errors).every(Boolean)).toBe(true)
  Object.assign(form, { name: 'Beta', apiUrl: 'https://example.com', officialSite: '', proxyMode: '' })
  form.apiKeys[0].value = 'updated'
  await directory.submitEditor()
  expect(save).toHaveBeenCalledOnce()
  expect(directory.editorState.errors).toBe(errors)
  expect(errors).toEqual({ name: '', apiUrl: '', officialSite: '', proxyUrl: '', apiKeys: '' })
})
