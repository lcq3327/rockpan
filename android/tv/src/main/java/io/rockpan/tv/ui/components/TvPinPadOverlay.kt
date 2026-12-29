package io.rockpan.tv.ui.components

import android.view.KeyEvent as AndroidKeyEvent
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.rockpan.tv.isValidTvPinFormat
import io.rockpan.tv.ui.TvCardSurface
import io.rockpan.tv.ui.TvPrimaryButton
import io.rockpan.tv.ui.theme.TvPalette
import kotlinx.coroutines.delay

enum class TvPinMode {
    UNLOCK,
    SETUP,
    VERIFY_FOR_ACTION
}

/**
 * 面向客厅遥控器的 4～6 位数字 PIN 键盘浮层。
 * 同时支持方向键选择数字与遥控器/外接键盘数字键直接输入。
 */
@Composable
fun TvPinPadOverlay(
    mode: TvPinMode,
    title: String,
    subtitle: String,
    dismissible: Boolean,
    onVerify: (String) -> Boolean = { false },
    onUnlocked: () -> Unit = {},
    onPinConfirmed: (String) -> Unit = {},
    onCancel: () -> Unit = {}
) {
    val firstKeyFocus = remember { FocusRequester() }
    var input by remember { mutableStateOf("") }
    var firstSetupPin by remember { mutableStateOf<String?>(null) }
    var errorMsg by remember { mutableStateOf<String?>(null) }
    var failCount by remember { mutableIntStateOf(0) }
    var cooldownSec by remember { mutableIntStateOf(0) }

    LaunchedEffect(Unit) {
        runCatching { firstKeyFocus.requestFocus() }
    }

    LaunchedEffect(cooldownSec) {
        if (cooldownSec <= 0) return@LaunchedEffect
        delay(1_000L)
        cooldownSec -= 1
    }

    BackHandler(enabled = dismissible) {
        onCancel()
    }

    fun appendDigit(d: Char) {
        if (cooldownSec > 0 || input.length >= 6) return
        errorMsg = null
        input += d
    }

    fun backspace() {
        if (input.isNotEmpty()) {
            input = input.dropLast(1)
            errorMsg = null
        }
    }

    fun submit() {
        if (cooldownSec > 0) return
        if (!isValidTvPinFormat(input)) {
            errorMsg = "请输入 4～6 位数字 PIN 码"
            return
        }
        when (mode) {
            TvPinMode.SETUP -> {
                val first = firstSetupPin
                if (first == null) {
                    firstSetupPin = input
                    input = ""
                    errorMsg = null
                } else if (first == input) {
                    val confirmed = input
                    input = ""
                    firstSetupPin = null
                    onPinConfirmed(confirmed)
                } else {
                    errorMsg = "两次输入的 PIN 不一致，请重新设置"
                    firstSetupPin = null
                    input = ""
                }
            }

            TvPinMode.UNLOCK, TvPinMode.VERIFY_FOR_ACTION -> {
                if (onVerify(input)) {
                    failCount = 0
                    input = ""
                    errorMsg = null
                    onUnlocked()
                } else {
                    failCount += 1
                    input = ""
                    if (failCount >= 5) {
                        cooldownSec = 15
                        failCount = 0
                        errorMsg = "连续输错 5 次，请等待 15 秒后再试"
                    } else {
                        errorMsg = "PIN 码不正确（剩余 ${5 - failCount} 次机会）"
                    }
                }
            }
        }
    }

    val effectiveSubtitle = if (mode == TvPinMode.SETUP && firstSetupPin != null) {
        "请再次输入相同的 4～6 位 PIN 码以确认"
    } else {
        subtitle
    }

    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(TvPalette.Background.copy(alpha = 0.96f))
            .onPreviewKeyEvent { ev ->
                val native = ev.nativeKeyEvent
                if (native.action != AndroidKeyEvent.ACTION_DOWN) return@onPreviewKeyEvent false
                when (native.keyCode) {
                    in AndroidKeyEvent.KEYCODE_0..AndroidKeyEvent.KEYCODE_9 -> {
                        appendDigit(('0' + (native.keyCode - AndroidKeyEvent.KEYCODE_0)))
                        true
                    }

                    AndroidKeyEvent.KEYCODE_DEL -> {
                        backspace()
                        true
                    }

                    else -> false
                }
            },
        contentAlignment = Alignment.Center
    ) {
        Column(
            modifier = Modifier
                .width(440.dp)
                .background(TvPalette.Surface, RoundedCornerShape(22.dp))
                .padding(horizontal = 32.dp, vertical = 28.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(16.dp)
        ) {
            Text(
                text = title,
                color = TvPalette.TextPrimary,
                fontSize = 23.sp,
                fontWeight = FontWeight.Bold
            )
            Text(
                text = effectiveSubtitle,
                color = TvPalette.TextSecondary,
                fontSize = 14.sp
            )

            // 6 格圆点进度指示
            Row(
                horizontalArrangement = Arrangement.spacedBy(14.dp),
                verticalAlignment = Alignment.CenterVertically,
                modifier = Modifier.padding(vertical = 6.dp)
            ) {
                repeat(6) { idx ->
                    val filled = idx < input.length
                    Box(
                        modifier = Modifier
                            .size(16.dp)
                            .background(
                                color = if (filled) TvPalette.FocusRing else TvPalette.Border,
                                shape = CircleShape
                            )
                    )
                }
            }

            if (errorMsg != null) {
                Text(text = errorMsg.orEmpty(), color = TvPalette.Danger, fontSize = 13.sp)
            } else if (cooldownSec > 0) {
                Text(text = "锁定冷却中：${cooldownSec}s", color = TvPalette.Warning, fontSize = 13.sp)
            } else {
                Spacer(modifier = Modifier.height(18.dp))
            }

            val rows = listOf(
                listOf("1", "2", "3"),
                listOf("4", "5", "6"),
                listOf("7", "8", "9"),
                listOf("退格", "0", "确认")
            )
            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                rows.forEachIndexed { rIdx, row ->
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(12.dp)
                    ) {
                        row.forEachIndexed { cIdx, key ->
                            val isFirst = rIdx == 0 && cIdx == 0
                            TvCardSurface(
                                onClick = {
                                    when (key) {
                                        "退格" -> backspace()
                                        "确认" -> submit()
                                        else -> appendDigit(key[0])
                                    }
                                },
                                modifier = Modifier
                                    .weight(1f)
                                    .then(if (isFirst) Modifier.focusRequester(firstKeyFocus) else Modifier)
                            ) {
                                Box(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .padding(vertical = 14.dp),
                                    contentAlignment = Alignment.Center
                                ) {
                                    Text(
                                        text = key,
                                        color = when (key) {
                                            "确认" -> TvPalette.FocusRing
                                            "退格" -> TvPalette.TextSecondary
                                            else -> TvPalette.TextPrimary
                                        },
                                        fontSize = if (key.length == 1) 20.sp else 15.sp,
                                        fontWeight = FontWeight.SemiBold
                                    )
                                }
                            }
                        }
                    }
                }
            }

            if (dismissible) {
                TvPrimaryButton(label = "取消", onClick = onCancel)
            }
        }
    }
}
