import { computed, ref, type Ref } from 'vue'
import type { DriveEntityDTO, DriveFileEntryDTO } from '../api/client'

export function useFileSelection(options: {
  filteredEntries: Ref<DriveFileEntryDTO[]>
  activeDrive: Ref<DriveEntityDTO | null>
  onSelectFile: (payload: { drive: DriveEntityDTO; entry: DriveFileEntryDTO } | null) => void
}) {
  const selectedPaths = ref<string[]>([])

  const selectedEntries = computed(() => {
    const s = new Set(selectedPaths.value)
    return options.filteredEntries.value.filter((e) => s.has(e.path))
  })

  const allVisibleSelected = computed(
    () =>
      options.filteredEntries.value.length > 0 &&
      selectedEntries.value.length === options.filteredEntries.value.length
  )

  const selectedFileTotalBytes = computed(() =>
    selectedEntries.value.reduce((acc, e) => acc + (e.is_dir ? 0 : Math.max(0, e.size)), 0)
  )

  function syncInspectorSingleSelection(paths: string[]) {
    const drv = options.activeDrive.value
    if (drv && paths.length === 1) {
      const single = options.filteredEntries.value.find((e) => e.path === paths[0])
      if (single) {
        options.onSelectFile({ drive: drv, entry: single })
        return
      }
    }
    options.onSelectFile(null)
  }

  function handleEntrySelect(payload: {
    entry: DriveFileEntryDTO
    multi: boolean
    range: boolean
  }) {
    const list = options.filteredEntries.value
    const p = payload.entry.path

    if (payload.range && selectedPaths.value.length > 0) {
      const last = selectedPaths.value[selectedPaths.value.length - 1]
      const i1 = list.findIndex((e) => e.path === last)
      const i2 = list.findIndex((e) => e.path === p)
      if (i1 >= 0 && i2 >= 0) {
        const [lo, hi] = i1 <= i2 ? [i1, i2] : [i2, i1]
        selectedPaths.value = list.slice(lo, hi + 1).map((e) => e.path)
      } else {
        selectedPaths.value = [p]
      }
    } else if (payload.multi) {
      const idx = selectedPaths.value.indexOf(p)
      if (idx >= 0) {
        selectedPaths.value = selectedPaths.value.filter((item) => item !== p)
      } else {
        selectedPaths.value = [...selectedPaths.value, p]
      }
    } else {
      selectedPaths.value = [p]
    }

    syncInspectorSingleSelection(selectedPaths.value)
  }

  function handleEntrySelectSet(paths: string[]) {
    selectedPaths.value = paths
    syncInspectorSingleSelection(paths)
  }

  function handleClearSelection() {
    if (selectedPaths.value.length === 0) return
    selectedPaths.value = []
    options.onSelectFile(null)
  }

  function handleToggleItem(entry: DriveFileEntryDTO) {
    handleEntrySelect({ entry, multi: true, range: false })
  }

  function handleSelectAll() {
    if (options.filteredEntries.value.length === 0) return
    handleEntrySelectSet(options.filteredEntries.value.map((e) => e.path))
  }

  function handleToggleSelectAll() {
    if (allVisibleSelected.value) {
      handleClearSelection()
    } else {
      handleSelectAll()
    }
  }

  function handleInvertSelection() {
    if (options.filteredEntries.value.length === 0) return
    const cur = new Set(selectedPaths.value)
    const next = options.filteredEntries.value
      .filter((e) => !cur.has(e.path))
      .map((e) => e.path)
    handleEntrySelectSet(next)
  }

  return {
    selectedPaths,
    selectedEntries,
    allVisibleSelected,
    selectedFileTotalBytes,
    handleEntrySelect,
    handleEntrySelectSet,
    handleClearSelection,
    handleToggleItem,
    handleSelectAll,
    handleToggleSelectAll,
    handleInvertSelection
  }
}
