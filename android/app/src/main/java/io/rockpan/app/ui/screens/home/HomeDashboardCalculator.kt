package io.rockpan.app.ui.screens.home

import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.XferTasksResponseDto

data class QuotaSegment(
    val id: String,
    val label: String,
    val driver: String,
    val usedBytes: Long,
    val fraction: Float,
    val isOther: Boolean = false
)

data class HomeDashboardSummary(
    val totalDrivesCount: Int = 0,
    val mountedDrivesCount: Int = 0,
    val unionPoolsCount: Int = 0,
    val totalQuotaBytes: Long = 0L,
    val usedQuotaBytes: Long = 0L,
    val usedPercent: Int = 0,
    val unreportedQuotaDrives: Int = 0,
    val segments: List<QuotaSegment> = emptyList(),
    val activeTransfersCount: Int = 0,
    val totalDownloadBps: Long = 0L,
    val totalUploadBps: Long = 0L
)

object HomeDashboardCalculator {

    private const val MAX_NAMED_SEGMENTS = 5

    /**
     * 首页排序规则：合并池置顶 -> 已挂载普通盘 -> 未挂载普通盘 -> 临时分享挂载垫底，同组保持稳定序。
     */
    fun sortDrivesForDisplay(drives: List<DriveEntityDto>): List<DriveEntityDto> {
        return drives.withIndex()
            .sortedWith(
                compareBy<IndexedValue<DriveEntityDto>>(
                    { (_, d) ->
                        when {
                            d.isUnionPool -> 0
                            !d.isTempShare && d.mounted -> 1
                            !d.isTempShare -> 2
                            else -> 3
                        }
                    },
                    { (idx, _) -> idx }
                )
            )
            .map { it.value }
    }

    /**
     * 统计首页总容量与活跃传输状态。
     * 严格排除合并池（isUnionPool）与临时分享（isTempShare），避免重复累加成员网盘配额。
     */
    fun computeSummary(
        drives: List<DriveEntityDto>,
        xferResp: XferTasksResponseDto?
    ): HomeDashboardSummary {
        val regularDrives = drives.filter { !it.isUnionPool && !it.isTempShare }
        val quotaDrives = regularDrives.filter { it.quota.total > 0L }
        val unreportedCount = regularDrives.size - quotaDrives.size

        val totalQuota = quotaDrives.sumOf { it.quota.total.coerceAtLeast(0L) }
        val usedQuota = quotaDrives.sumOf { it.quota.used.coerceAtLeast(0L) }
        val usedPercent = if (totalQuota > 0L) {
            ((usedQuota.toDouble() / totalQuota.toDouble()) * 100.0).toInt().coerceIn(0, 100)
        } else {
            0
        }

        val usedCandidates = quotaDrives
            .filter { it.quota.used > 0L }
            .sortedByDescending { it.quota.used }
        val segments = if (totalQuota > 0L && usedCandidates.isNotEmpty()) {
            val head = usedCandidates.take(MAX_NAMED_SEGMENTS)
            val tail = usedCandidates.drop(MAX_NAMED_SEGMENTS)
            buildList {
                for (drive in head) {
                    val label = drive.name.ifBlank { drive.driverTitle.ifBlank { drive.driver } }
                    add(
                        QuotaSegment(
                            id = drive.id,
                            label = label,
                            driver = drive.driver,
                            usedBytes = drive.quota.used,
                            fraction = (drive.quota.used.toFloat() / totalQuota.toFloat()).coerceIn(0.005f, 1f)
                        )
                    )
                }
                if (tail.isNotEmpty()) {
                    val otherUsed = tail.sumOf { it.quota.used.coerceAtLeast(0L) }
                    if (otherUsed > 0L) {
                        add(
                            QuotaSegment(
                                id = "__other__",
                                label = "其他",
                                driver = "",
                                usedBytes = otherUsed,
                                fraction = (otherUsed.toFloat() / totalQuota.toFloat()).coerceIn(0.005f, 1f),
                                isOther = true
                            )
                        )
                    }
                }
            }
        } else {
            emptyList()
        }

        val activeTransfers = xferResp?.tasks?.count {
            it.status == "running" || it.status == "queued"
        } ?: 0

        return HomeDashboardSummary(
            totalDrivesCount = regularDrives.size,
            mountedDrivesCount = regularDrives.count { it.mounted },
            unionPoolsCount = drives.count { it.isUnionPool },
            totalQuotaBytes = totalQuota,
            usedQuotaBytes = usedQuota,
            usedPercent = usedPercent,
            unreportedQuotaDrives = unreportedCount,
            segments = segments,
            activeTransfersCount = activeTransfers,
            totalDownloadBps = xferResp?.summary?.totalDownloadBps ?: 0L,
            totalUploadBps = xferResp?.summary?.totalUploadBps ?: 0L
        )
    }
}
