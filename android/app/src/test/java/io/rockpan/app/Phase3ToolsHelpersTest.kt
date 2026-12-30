package io.rockpan.app

import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.model.BatchRenamePreviewItemDto
import io.rockpan.app.data.model.BatchRenameRuleDto
import io.rockpan.app.data.model.DedupeFileDto
import io.rockpan.app.data.model.DedupeGroupDto
import io.rockpan.app.data.model.DriveCryptDto
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.UnionMemberDto
import io.rockpan.app.ui.screens.tools.MAX_MIGRATION_BUNDLE_BYTES
import io.rockpan.app.ui.screens.tools.autoRuleActionLabel
import io.rockpan.app.ui.screens.tools.calculateSelectedDedupeBytes
import io.rockpan.app.ui.screens.tools.countExecutableRenames
import io.rockpan.app.ui.screens.tools.dedupeFileKey
import io.rockpan.app.ui.screens.tools.eligibleUnionMemberDrives
import io.rockpan.app.ui.screens.tools.findGroupsWithAllCopiesSelected
import io.rockpan.app.ui.screens.tools.formatMigrationDomainLabel
import io.rockpan.app.ui.screens.tools.parseMatchExtensions
import io.rockpan.app.ui.screens.tools.selectRedundantCopiesKeepingNewest
import io.rockpan.app.ui.screens.tools.unionReadPolicyLabel
import io.rockpan.app.ui.screens.tools.unionWritePolicyLabel
import io.rockpan.app.ui.screens.tools.validateAutoRuleInput
import io.rockpan.app.ui.screens.tools.validateBatchRenameRules
import io.rockpan.app.ui.screens.tools.validateMigrationExportPassphrase
import io.rockpan.app.ui.screens.tools.validateMigrationImportInput
import io.rockpan.app.ui.screens.tools.validateUnionPoolInput
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class Phase3ToolsHelpersTest {

    @Test
    fun `selectRedundantCopiesKeepingNewest keeps newest copy when all deletable`() {
        val g1 = DedupeGroupDto(
            id = "g1",
            name = "video.mp4",
            files = listOf(
                DedupeFileDto(driveId = "d1", path = "/new.mp4", size = 100L, modTime = 300L, canDelete = true),
                DedupeFileDto(driveId = "d2", path = "/mid.mp4", size = 100L, modTime = 200L, canDelete = true),
                DedupeFileDto(driveId = "d1", path = "/old.mp4", size = 100L, modTime = 100L, canDelete = true)
            )
        )
        val selected = selectRedundantCopiesKeepingNewest(listOf(g1))
        assertEquals(
            setOf(dedupeFileKey("d2", "/mid.mp4"), dedupeFileKey("d1", "/old.mp4")),
            selected
        )
        assertEquals(200L, calculateSelectedDedupeBytes(listOf(g1), selected))
        assertTrue(findGroupsWithAllCopiesSelected(listOf(g1), selected).isEmpty())
    }

    @Test
    fun `selectRedundantCopiesKeepingNewest prefers keeping non-deletable copy`() {
        val g1 = DedupeGroupDto(
            id = "g2",
            name = "doc.pdf",
            files = listOf(
                DedupeFileDto(driveId = "d1", path = "/new.pdf", size = 50L, modTime = 500L, canDelete = true),
                DedupeFileDto(driveId = "d_ro", path = "/ro.pdf", size = 50L, modTime = 100L, canDelete = false)
            )
        )
        val selected = selectRedundantCopiesKeepingNewest(listOf(g1))
        assertEquals(setOf(dedupeFileKey("d1", "/new.pdf")), selected)

        val allSelected = setOf(dedupeFileKey("d1", "/new.pdf"), dedupeFileKey("d_ro", "/ro.pdf"))
        assertEquals(listOf("doc.pdf"), findGroupsWithAllCopiesSelected(listOf(g1), allSelected))
    }

    @Test
    fun `validateBatchRenameRules and countExecutableRenames handle edge cases`() {
        assertNotNull(validateBatchRenameRules(emptyList()))
        assertNotNull(validateBatchRenameRules(listOf(BatchRenameRuleDto(type = "replace", find = ""))))
        assertNull(validateBatchRenameRules(listOf(BatchRenameRuleDto(type = "replace", find = "old", replace = "new"))))
        assertNotNull(validateBatchRenameRules(listOf(BatchRenameRuleDto(type = "affix"))))
        assertNull(validateBatchRenameRules(listOf(BatchRenameRuleDto(type = "affix", prefix = "pre_"))))
        assertNotNull(validateBatchRenameRules(listOf(BatchRenameRuleDto(type = "sequence", start = 0, step = 1, padWidth = 2))))
        assertNotNull(validateBatchRenameRules(listOf(BatchRenameRuleDto(type = "sequence", start = 1, step = 1, padWidth = 9))))
        assertNull(validateBatchRenameRules(listOf(BatchRenameRuleDto(type = "sequence", start = 1, step = 2, padWidth = 3))))
        assertNotNull(validateBatchRenameRules(listOf(BatchRenameRuleDto(type = "case", caseMode = "weird"))))
        assertNull(validateBatchRenameRules(listOf(BatchRenameRuleDto(type = "case", caseMode = "ext_lower"))))
        assertNull(validateBatchRenameRules(listOf(BatchRenameRuleDto(type = "episode"))))
        assertNull(validateBatchRenameRules(listOf(BatchRenameRuleDto(type = "trim"))))

        val items = listOf(
            BatchRenamePreviewItemDto(srcPath = "/a", dstPath = "/a1", status = "ok"),
            BatchRenamePreviewItemDto(srcPath = "/b", dstPath = "/b", status = "unchanged"),
            BatchRenamePreviewItemDto(srcPath = "/c", dstPath = "/d", status = "conflict_existing")
        )
        assertEquals(1, countExecutableRenames(items))
    }

    @Test
    fun `parseMatchExtensions and validateAutoRuleInput normalize and guard paths`() {
        assertEquals(
            listOf(".pdf", ".jpg", ".mp4"),
            parseMatchExtensions("PDF, .jpg；mp4  pdf\n.")
        )
        assertEquals("加密移入保险箱", autoRuleActionLabel("encrypt_in"))

        assertNotNull(
            validateAutoRuleInput("", "local", "/sdcard/DL", "", "", "d1", "/d1/Archive", "copy_to", 0, 0, 60)
        )
        assertNotNull(
            validateAutoRuleInput("r1", "local", "relative/path", "", "", "d1", "/d1/Archive", "copy_to", 0, 0, 60)
        )
        assertNotNull(
            validateAutoRuleInput("r1", "cloud", "", "d1", "/d1/Inbox", "d1", "/d1/Inbox", "move_to", 0, 0, 60)
        )
        assertNotNull(
            validateAutoRuleInput("r1", "local", "/sdcard/DL", "", "", "d1", "/d1/Archive", "copy_to", 100, 50, 60)
        )
        assertNotNull(
            validateAutoRuleInput("r1", "local", "/sdcard/DL", "", "", "d1", "/d1/Archive", "copy_to", 0, 0, -1)
        )
        assertNull(
            validateAutoRuleInput("r1", "local", "/sdcard/DL", "", "", "d1", "/d1/Archive", "copy_to", 0, 0, 60)
        )
        assertNull(
            validateAutoRuleInput("r2", "cloud", "", "d1", "/d1/Inbox", "d2", "/d2/Out", "move_to", 10, 100, 0)
        )
    }

    @Test
    fun `eligibleUnionMemberDrives and validateUnionPoolInput enforce isolation rules`() {
        val drives = listOf(
            DriveEntityDto(id = "d_ok", name = "Normal"),
            DriveEntityDto(id = "d_scoped", name = "Scoped", crypt = DriveCryptDto(enabled = true, scopePrefix = "/vault")),
            DriveEntityDto(id = "d_whole_crypt", name = "FullCrypt", crypt = DriveCryptDto(enabled = true, scopePrefix = "")),
            DriveEntityDto(id = "u1", name = "Pool", isUnionPool = true),
            DriveEntityDto(id = "sh1", name = "Share", isTempShare = true)
        )
        assertEquals(listOf("d_ok", "d_scoped"), eligibleUnionMemberDrives(drives).map { it.id })
        assertEquals("优先剩余空间最大", unionWritePolicyLabel("most_free"))
        assertEquals("合并全部成员目录", unionReadPolicyLabel("all_merge"))

        assertNotNull(validateUnionPoolInput("", listOf(UnionMemberDto("d_ok", "/"))))
        assertNotNull(validateUnionPoolInput("Pool", emptyList()))
        assertNotNull(validateUnionPoolInput("Pool", listOf(UnionMemberDto("d_ok", "/a/../b"))))
        assertNotNull(
            validateUnionPoolInput(
                "Pool",
                listOf(UnionMemberDto("d_ok", "/sub/"), UnionMemberDto("d_ok", "/sub"))
            )
        )
        assertNull(
            validateUnionPoolInput(
                "Pool",
                listOf(UnionMemberDto("d_ok", "/"), UnionMemberDto("d_scoped", "/media"))
            )
        )
    }

    @Test
    fun `migration passphrase and bundle size validation work`() {
        assertNotNull(validateMigrationExportPassphrase("short123", "short123"))
        assertNotNull(validateMigrationExportPassphrase("long-pass-1234", "mismatch-1234"))
        assertNull(validateMigrationExportPassphrase("long-pass-1234", "long-pass-1234"))

        assertNotNull(validateMigrationImportInput(0L, "long-pass-1234"))
        assertNotNull(validateMigrationImportInput(MAX_MIGRATION_BUNDLE_BYTES + 1L, "long-pass-1234"))
        assertNotNull(validateMigrationImportInput(1024L, "short"))
        assertNull(validateMigrationImportInput(2048L, "long-pass-1234"))
        assertEquals("网盘账号凭据", formatMigrationDomainLabel("account"))
        assertEquals("加密回收站密钥", formatMigrationDomainLabel("trash"))
        assertEquals("MCP 接入密钥", formatMigrationDomainLabel("mcp"))
        assertEquals(RockPanApiClient.MAX_MIGRATION_BUNDLE_BYTES, MAX_MIGRATION_BUNDLE_BYTES)
    }
}
