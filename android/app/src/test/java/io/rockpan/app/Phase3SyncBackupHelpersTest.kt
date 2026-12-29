package io.rockpan.app

import io.rockpan.app.data.model.DriveCryptDto
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.FolderDiffItemDto
import io.rockpan.app.ui.screens.sync.backupDeletePolicyLabel
import io.rockpan.app.ui.screens.sync.backupSourceKindLabel
import io.rockpan.app.ui.screens.sync.diffCategoryLabel
import io.rockpan.app.ui.screens.sync.eligibleSyncCloudDrives
import io.rockpan.app.ui.screens.sync.filterDiffItems
import io.rockpan.app.ui.screens.sync.filterSyncableDiffPaths
import io.rockpan.app.ui.screens.sync.joinMountVfsPath
import io.rockpan.app.ui.screens.sync.syncActionLabel
import io.rockpan.app.ui.screens.sync.syncConflictPolicyLabel
import io.rockpan.app.ui.screens.sync.syncConflictSideLabel
import io.rockpan.app.ui.screens.sync.syncDeletePolicyLabel
import io.rockpan.app.ui.screens.sync.validateBackupJobInput
import io.rockpan.app.ui.screens.sync.validateSyncPairInput
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class Phase3SyncBackupHelpersTest {

    @Test
    fun joinAndDiffHelpersFilterAdditiveSyncPathsSafely() {
        assertEquals("/drive-a/Photos", joinMountVfsPath("/drive-a/", "/Photos/"))
        assertEquals("/drive-a", joinMountVfsPath("drive-a", "/"))
        assertEquals("/sub", joinMountVfsPath("", "sub"))
        assertEquals("/", joinMountVfsPath("", "/"))

        val items = listOf(
            FolderDiffItemDto(relPath = "onlyL.txt", category = "only_left"),
            FolderDiffItemDto(relPath = "onlyR.txt", category = "only_right"),
            FolderDiffItemDto(relPath = "mod.txt", category = "size_or_time_diff"),
            FolderDiffItemDto(relPath = "same.txt", category = "identical")
        )
        assertEquals("仅左侧", diffCategoryLabel("only_left"))
        assertEquals("仅右侧", diffCategoryLabel("only_right"))
        assertEquals("大小/时间不同", diffCategoryLabel("size_or_time_diff"))
        assertEquals("一致", diffCategoryLabel("identical"))

        assertEquals(3, filterDiffItems(items, "diff").size)
        assertEquals(4, filterDiffItems(items, "all").size)
        assertEquals(listOf("onlyR.txt"), filterDiffItems(items, "only_right").map { it.relPath })

        val allSelected = items.map { it.relPath }.toSet()
        assertEquals(listOf("onlyL.txt", "mod.txt"), filterSyncableDiffPaths(items, allSelected, "left_to_right"))
        assertEquals(listOf("onlyR.txt", "mod.txt"), filterSyncableDiffPaths(items, allSelected, "right_to_left"))
        assertTrue(filterSyncableDiffPaths(items, allSelected, "unknown").isEmpty())
    }

    @Test
    fun twoWaySyncHelpersExcludeInvalidDrivesAndValidateInputs() {
        val drives = listOf(
            DriveEntityDto(id = "ok", name = "普通盘"),
            DriveEntityDto(id = "ro", name = "只读盘", readOnly = true),
            DriveEntityDto(id = "pool", name = "合并池", isUnionPool = true),
            DriveEntityDto(id = "tmp", name = "临时分享", isTempShare = true),
            DriveEntityDto(id = "enc", name = "全盘加密", crypt = DriveCryptDto(enabled = true, scopePrefix = "")),
            DriveEntityDto(id = "scoped", name = "部分加密", crypt = DriveCryptDto(enabled = true, scopePrefix = "/sec"))
        )
        assertEquals(listOf("ok", "scoped"), eligibleSyncCloudDrives(drives).map { it.id })

        assertNotNull(validateSyncPairInput("", "/storage/emulated/0/Docs", "ok", "/drive-ok/Docs"))
        assertNotNull(validateSyncPairInput("Docs", "relative/path", "ok", "/drive-ok/Docs"))
        assertNotNull(validateSyncPairInput("Docs", "/storage/emulated/0/Docs", "", "/drive-ok/Docs"))
        assertNull(validateSyncPairInput("Docs", "/storage/emulated/0/Docs", "ok", "/drive-ok/Docs"))

        assertEquals("保留双方副本", syncConflictPolicyLabel("keep_both"))
        assertEquals("仅移入回收站", syncDeletePolicyLabel("trash_only"))
        assertEquals("冲突副本", syncActionLabel("conflict_copy"))
        assertEquals("双方同时变更", syncConflictSideLabel("both"))
    }

    @Test
    fun backupHelpersValidateCloudNestingAndMirrorConfirm() {
        assertEquals("云盘 → 云盘", backupSourceKindLabel("cloud"))
        assertEquals("本机 → 云盘", backupSourceKindLabel("local"))
        assertEquals("镜像删除", backupDeletePolicyLabel("mirror"))
        assertEquals("增量保留", backupDeletePolicyLabel("keep"))

        // local keep valid
        assertNull(
            validateBackupJobInput(
                label = "工作备份",
                sourceKind = "local",
                localDir = "/storage/emulated/0/Documents",
                sourceVfsDir = "",
                targetAccountId = "d1",
                targetVfsDir = "/drive-1/Backup",
                deletePolicy = "keep",
                confirmMirror = ""
            )
        )
        // mirror mismatch rejected
        assertNotNull(
            validateBackupJobInput(
                label = "工作备份",
                sourceKind = "local",
                localDir = "/storage/emulated/0/Documents",
                sourceVfsDir = "",
                targetAccountId = "d1",
                targetVfsDir = "/drive-1/Backup",
                deletePolicy = "mirror",
                confirmMirror = "错误名称"
            )
        )
        // mirror exact match allowed
        assertNull(
            validateBackupJobInput(
                label = "工作备份",
                sourceKind = "local",
                localDir = "/storage/emulated/0/Documents",
                sourceVfsDir = "",
                targetAccountId = "d1",
                targetVfsDir = "/drive-1/Backup",
                deletePolicy = "mirror",
                confirmMirror = "工作备份"
            )
        )
        // cloud nested dirs rejected
        assertNotNull(
            validateBackupJobInput(
                label = "云备",
                sourceKind = "cloud",
                localDir = "",
                sourceVfsDir = "/drive-1/Photos",
                targetAccountId = "d1",
                targetVfsDir = "/drive-1/Photos/Sub",
                deletePolicy = "keep",
                confirmMirror = ""
            )
        )
        // cloud distinct dirs allowed
        assertNull(
            validateBackupJobInput(
                label = "云备",
                sourceKind = "cloud",
                localDir = "",
                sourceVfsDir = "/drive-1/Photos",
                targetAccountId = "d2",
                targetVfsDir = "/drive-2/PhotosBackup",
                deletePolicy = "keep",
                confirmMirror = ""
            )
        )
    }
}
