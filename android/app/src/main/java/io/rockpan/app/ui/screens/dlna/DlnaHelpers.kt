package io.rockpan.app.ui.screens.dlna

import io.rockpan.app.ui.screens.preview.PreviewKind
import io.rockpan.app.ui.screens.preview.classifyPreviewKind

fun isDlnaCastableMedia(fileName: String, category: String = ""): Boolean {
    val kind = classifyPreviewKind(fileName, category)
    return kind == PreviewKind.VIDEO || kind == PreviewKind.AUDIO
}

fun formatDlnaSeconds(sec: Int): String {
    val safe = sec.coerceAtLeast(0)
    val h = safe / 3600
    val m = (safe % 3600) / 60
    val s = safe % 60
    return if (h > 0) {
        "%d:%02d:%02d".format(h, m, s)
    } else {
        "%02d:%02d".format(m, s)
    }
}

fun clampDlnaSeekSec(targetSec: Int, durationSec: Int): Int {
    val safeTarget = targetSec.coerceAtLeast(0)
    return if (durationSec > 0) safeTarget.coerceAtMost(durationSec) else safeTarget
}
