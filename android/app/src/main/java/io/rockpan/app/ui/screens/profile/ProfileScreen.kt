package io.rockpan.app.ui.screens.profile

import android.content.Intent
import android.net.Uri
import android.os.Build
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.automirrored.outlined.CompareArrows
import androidx.compose.material.icons.automirrored.outlined.OpenInNew
import androidx.compose.material.icons.outlined.Archive
import androidx.compose.material.icons.outlined.AutoFixHigh
import androidx.compose.material.icons.outlined.Backup
import androidx.compose.material.icons.outlined.BatteryChargingFull
import androidx.compose.material.icons.outlined.Build
import androidx.compose.material.icons.outlined.CheckCircle
import androidx.compose.material.icons.outlined.ChevronRight
import androidx.compose.material.icons.outlined.CleaningServices
import androidx.compose.material.icons.outlined.CloudDownload
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material.icons.outlined.ContentPaste
import androidx.compose.material.icons.outlined.DeleteOutline
import androidx.compose.material.icons.outlined.Devices
import androidx.compose.material.icons.outlined.Fingerprint
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.FolderOpen
import androidx.compose.material.icons.outlined.History
import androidx.compose.material.icons.outlined.Layers
import androidx.compose.material.icons.outlined.Link
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material.icons.outlined.NotificationsActive
import androidx.compose.material.icons.outlined.OfflinePin
import androidx.compose.material.icons.outlined.QrCodeScanner
import androidx.compose.material.icons.outlined.Security
import androidx.compose.material.icons.outlined.Shield
import androidx.compose.material.icons.outlined.Storage
import androidx.compose.material.icons.outlined.Sync
import androidx.compose.material.icons.outlined.SystemUpdate
import androidx.compose.material.icons.outlined.Tune
import androidx.compose.material.icons.outlined.Visibility
import androidx.compose.material.icons.outlined.VisibilityOff
import androidx.compose.material.icons.outlined.WarningAmber
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ExposedDropdownMenuBox
import androidx.compose.material3.ExposedDropdownMenuDefaults
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.MenuAnchorType
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.VerticalDivider
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.auth.BiometricVaultHelper
import io.rockpan.app.data.auth.findFragmentActivity
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.PreflightResponseDto
import io.rockpan.app.data.model.VaultStatusDto
import io.rockpan.app.data.prefs.ThemeMode
import io.rockpan.app.data.prefs.UiPreferences
import io.rockpan.app.data.system.AndroidKeepAliveHelper
import io.rockpan.app.ui.components.InfoHelpButton
import io.rockpan.app.ui.components.RockPanEmptyView
import io.rockpan.app.ui.components.RockPanSurfaceCard
import io.rockpan.app.ui.components.SemanticIconBadge
import io.rockpan.app.ui.screens.mount.LocalMountCenterScreen
import io.rockpan.app.ui.screens.sync.FolderDiffScreen
import io.rockpan.app.ui.screens.sync.OneWayBackupScreen
import io.rockpan.app.ui.screens.sync.TwoWaySyncScreen
import io.rockpan.app.ui.screens.syncmount.SyncMountScreen
import io.rockpan.app.ui.screens.tools.AutoRulesScreen
import io.rockpan.app.ui.screens.tools.DedupeCleanupScreen
import io.rockpan.app.ui.screens.tools.MigrationBackupScreen
import io.rockpan.app.ui.screens.tools.UnionPoolsScreen
import io.rockpan.app.ui.screens.trash.TrashCenterScreen
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.ui.theme.semanticColors
import io.rockpan.app.utils.formatByteSize
import io.rockpan.app.utils.formatMiddleEllipsis
import io.rockpan.app.utils.formatRelativeTime

/**
 * 纯原生 Material 3 「我的」基础中心：
 * 分享免转存解析、星标离线缓存、保险箱主密码保护、ROM 后台保活引导、SAF 入口与主题/缓存设置。
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ProfileScreen(
    apiClient: RockPanApiClient,
    state: ProfileUiState,
    vaultStatus: VaultStatusDto,
    preflight: PreflightResponseDto?,
    drives: List<DriveEntityDto>,
    uiPrefs: UiPreferences,
    plainCacheBytes: Long,
    cryptCacheBytes: Long,
    viewModel: ProfileViewModel,
    onThemeModeChange: (ThemeMode) -> Unit,
    onDynamicColorChange: (Boolean) -> Unit,
    onOpenSystemFiles: () -> Unit,
    onOpenTempShareDrive: (driveId: String) -> Unit,
    onClearAllCache: () -> Unit,
    onLockVault: () -> Unit,
    onCoreVaultLocked: () -> Unit,
    onDrivesMutated: () -> Unit,
    onShowHint: (String) -> Unit,
    pendingSyncMountUri: String? = null,
    onConsumePendingSyncMountUri: () -> Unit = {},
    isWideLayout: Boolean = false,
    modifier: Modifier = Modifier
) {
    val context = LocalContext.current
    val lifecycleOwner = LocalLifecycleOwner.current
    var batteryIgnored by remember { mutableStateOf(AndroidKeepAliveHelper.isBatteryOptimizationIgnored(context)) }
    var notifAllowed by remember { mutableStateOf(AndroidKeepAliveHelper.isNotificationsAllowed(context)) }

    DisposableEffect(lifecycleOwner) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_RESUME) {
                batteryIgnored = AndroidKeepAliveHelper.isBatteryOptimizationIgnored(context)
                notifAllowed = AndroidKeepAliveHelper.isNotificationsAllowed(context)
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose {
            lifecycleOwner.lifecycle.removeObserver(observer)
        }
    }

    BackHandler(enabled = state.subPage != ProfileSubPage.NONE) {
        viewModel.navigateBackSubPage()
    }

    if (isWideLayout) {
        val detailPage = if (state.subPage == ProfileSubPage.NONE) {
            ProfileSubPage.LOCAL_MOUNT
        } else {
            state.subPage
        }
        Row(modifier = modifier.fillMaxSize()) {
            ProfileMainContent(
                state = state,
                vaultStatus = vaultStatus,
                preflight = preflight,
                uiPrefs = uiPrefs,
                plainCacheBytes = plainCacheBytes,
                cryptCacheBytes = cryptCacheBytes,
                batteryIgnored = batteryIgnored,
                onOpenSubPage = { viewModel.openSubPage(it, fromToolbox = false) },
                onOpenMasterPassword = { viewModel.setShowMasterPasswordSheet(true) },
                onThemeModeChange = onThemeModeChange,
                onDynamicColorChange = onDynamicColorChange,
                onOpenSystemFiles = onOpenSystemFiles,
                onClearAllCache = onClearAllCache,
                onLockVault = onLockVault,
                onCheckUpdate = { viewModel.checkAppUpdates() },
                onShowHint = onShowHint,
                modifier = Modifier.width(360.dp)
            )
            VerticalDivider(color = MaterialTheme.colorScheme.outlineVariant)
            when (detailPage) {
                ProfileSubPage.ADVANCED_TOOLBOX -> AdvancedToolboxSubScreen(
                    state = state,
                    batteryIgnored = batteryIgnored,
                    onOpenTool = { viewModel.openSubPage(it, fromToolbox = true) },
                    onBack = { viewModel.navigateBackSubPage() },
                    showBackButton = false,
                    modifier = Modifier.weight(1f)
                )

                ProfileSubPage.OFFLINE_CACHE -> OfflineCacheSubScreen(
                    state = state,
                    viewModel = viewModel,
                    onBack = { viewModel.navigateBackSubPage() },
                    showBackButton = false,
                    modifier = Modifier.weight(1f)
                )

                ProfileSubPage.ROM_KEEPALIVE -> RomKeepAliveSubScreen(
                    state = state,
                    batteryIgnored = batteryIgnored,
                    notifAllowed = notifAllowed,
                    viewModel = viewModel,
                    onBack = { viewModel.navigateBackSubPage() },
                    onShowHint = onShowHint,
                    showBackButton = state.openedFromToolbox,
                    modifier = Modifier.weight(1f)
                )

                ProfileSubPage.TRASH_CENTER -> TrashCenterScreen(
                    drives = drives,
                    apiClient = apiClient,
                    onBack = { viewModel.navigateBackSubPage() },
                    onOpenDeleteSettings = { viewModel.pushSubPage(ProfileSubPage.PROXY_AND_DRIVES) },
                    onVaultLocked = onCoreVaultLocked,
                    onDataMutated = onDrivesMutated,
                    onFeedback = onShowHint,
                    showBackButton = state.subPageBackStack.isNotEmpty(),
                    modifier = Modifier.weight(1f)
                )

                ProfileSubPage.LAN_PAIRING -> LanPairingSubScreen(
                    state = state,
                    viewModel = viewModel,
                    onBack = { viewModel.navigateBackSubPage() },
                    onShowHint = onShowHint,
                    showBackButton = state.openedFromToolbox,
                    modifier = Modifier.weight(1f)
                )

                ProfileSubPage.SYNC_MOUNT -> SyncMountScreen(
                    apiClient = apiClient,
                    initialUri = pendingSyncMountUri,
                    onConsumeInitialUri = onConsumePendingSyncMountUri,
                    onBack = { viewModel.navigateBackSubPage() },
                    onVaultLocked = onCoreVaultLocked,
                    onDrivesSynced = {
                        viewModel.refreshOverview()
                        onDrivesMutated()
                    },
                    onFeedback = onShowHint,
                    showBackButton = false,
                    modifier = Modifier.weight(1f)
                )

                ProfileSubPage.LOCAL_MOUNT -> LocalMountCenterScreen(
                    apiClient = apiClient,
                    onBack = { viewModel.navigateBackSubPage() },
                    onOpenSystemFiles = onOpenSystemFiles,
                    onVaultLocked = onCoreVaultLocked,
                    onDrivesMutated = {
                        viewModel.refreshOverview()
                        onDrivesMutated()
                    },
                    onFeedback = onShowHint,
                    showBackButton = false,
                    modifier = Modifier.weight(1f)
                )

                ProfileSubPage.PROXY_AND_DRIVES -> ProxyAndDrivesSubScreen(
                    state = state,
                    drives = drives,
                    viewModel = viewModel,
                    onBack = { viewModel.navigateBackSubPage() },
                    showBackButton = state.openedFromToolbox || state.subPageBackStack.isNotEmpty(),
                    modifier = Modifier.weight(1f)
                )

                ProfileSubPage.OP_LOGS -> OpLogsSubScreen(
                    state = state,
                    viewModel = viewModel,
                    onBack = { viewModel.navigateBackSubPage() },
                    showBackButton = state.openedFromToolbox,
                    modifier = Modifier.weight(1f)
                )

                ProfileSubPage.FOLDER_DIFF -> FolderDiffScreen(
                    drives = drives,
                    apiClient = apiClient,
                    initialLeftCloud = state.initialDiffCloudTarget,
                    onConsumeInitialTarget = { viewModel.consumeInitialDiffTarget() },
                    onBack = { viewModel.navigateBackSubPage() },
                    onVaultLocked = onCoreVaultLocked,
                    onTransfersQueued = onDrivesMutated,
                    onFeedback = onShowHint,
                    showBackButton = state.openedFromToolbox,
                    modifier = Modifier.weight(1f)
                )

                ProfileSubPage.TWO_WAY_SYNC -> TwoWaySyncScreen(
                    drives = drives,
                    apiClient = apiClient,
                    onBack = { viewModel.navigateBackSubPage() },
                    onVaultLocked = onCoreVaultLocked,
                    onDataMutated = {
                        viewModel.refreshOverview()
                        onDrivesMutated()
                    },
                    onFeedback = onShowHint,
                    showBackButton = state.openedFromToolbox,
                    modifier = Modifier.weight(1f)
                )

                ProfileSubPage.ONE_WAY_BACKUP -> OneWayBackupScreen(
                    drives = drives,
                    apiClient = apiClient,
                    onBack = { viewModel.navigateBackSubPage() },
                    onVaultLocked = onCoreVaultLocked,
                    onDataMutated = {
                        viewModel.refreshOverview()
                        onDrivesMutated()
                    },
                    onFeedback = onShowHint,
                    showBackButton = state.openedFromToolbox,
                    modifier = Modifier.weight(1f)
                )

                ProfileSubPage.DEDUPE_CLEANUP -> DedupeCleanupScreen(
                    drives = drives,
                    apiClient = apiClient,
                    onBack = { viewModel.navigateBackSubPage() },
                    onOpenDeleteSettings = { viewModel.pushSubPage(ProfileSubPage.PROXY_AND_DRIVES) },
                    onVaultLocked = onCoreVaultLocked,
                    onDataMutated = onDrivesMutated,
                    onFeedback = onShowHint,
                    showBackButton = state.openedFromToolbox || state.subPageBackStack.isNotEmpty(),
                    modifier = Modifier.weight(1f)
                )

                ProfileSubPage.AUTO_RULES -> AutoRulesScreen(
                    drives = drives,
                    apiClient = apiClient,
                    onBack = { viewModel.navigateBackSubPage() },
                    onVaultLocked = onCoreVaultLocked,
                    onDataMutated = {
                        viewModel.refreshOverview()
                        onDrivesMutated()
                    },
                    onFeedback = onShowHint,
                    showBackButton = state.openedFromToolbox,
                    modifier = Modifier.weight(1f)
                )

                ProfileSubPage.UNION_POOLS -> UnionPoolsScreen(
                    drives = drives,
                    apiClient = apiClient,
                    onBack = { viewModel.navigateBackSubPage() },
                    onVaultLocked = onCoreVaultLocked,
                    onDataMutated = {
                        viewModel.refreshOverview()
                        onDrivesMutated()
                    },
                    onFeedback = onShowHint,
                    showBackButton = state.openedFromToolbox,
                    modifier = Modifier.weight(1f)
                )

                ProfileSubPage.MIGRATION_BACKUP -> MigrationBackupScreen(
                    apiClient = apiClient,
                    onBack = { viewModel.navigateBackSubPage() },
                    onVaultLocked = onCoreVaultLocked,
                    onDrivesMutated = {
                        viewModel.refreshOverview()
                        onDrivesMutated()
                    },
                    onFeedback = onShowHint,
                    showBackButton = state.openedFromToolbox,
                    modifier = Modifier.weight(1f)
                )

                ProfileSubPage.NONE, ProfileSubPage.SHARE_PARSER -> ShareParserSubScreen(
                    state = state,
                    drives = drives,
                    viewModel = viewModel,
                    onBack = { viewModel.navigateBackSubPage() },
                    onOpenTempShareDrive = onOpenTempShareDrive,
                    onShowHint = onShowHint,
                    showBackButton = false,
                    modifier = Modifier.weight(1f)
                )
            }
        }
    } else {
        when (state.subPage) {
            ProfileSubPage.NONE -> ProfileMainContent(
                state = state,
                vaultStatus = vaultStatus,
                preflight = preflight,
                uiPrefs = uiPrefs,
                plainCacheBytes = plainCacheBytes,
                cryptCacheBytes = cryptCacheBytes,
                batteryIgnored = batteryIgnored,
                onOpenSubPage = { viewModel.openSubPage(it, fromToolbox = false) },
                onOpenMasterPassword = { viewModel.setShowMasterPasswordSheet(true) },
                onThemeModeChange = onThemeModeChange,
                onDynamicColorChange = onDynamicColorChange,
                onOpenSystemFiles = onOpenSystemFiles,
                onClearAllCache = onClearAllCache,
                onLockVault = onLockVault,
                onCheckUpdate = { viewModel.checkAppUpdates() },
                onShowHint = onShowHint,
                modifier = modifier
            )

            ProfileSubPage.ADVANCED_TOOLBOX -> AdvancedToolboxSubScreen(
                state = state,
                batteryIgnored = batteryIgnored,
                onOpenTool = { viewModel.openSubPage(it, fromToolbox = true) },
                onBack = { viewModel.navigateBackSubPage() },
                modifier = modifier
            )

            ProfileSubPage.SHARE_PARSER -> ShareParserSubScreen(
                state = state,
                drives = drives,
                viewModel = viewModel,
                onBack = { viewModel.navigateBackSubPage() },
                onOpenTempShareDrive = onOpenTempShareDrive,
                onShowHint = onShowHint,
                modifier = modifier
            )

            ProfileSubPage.OFFLINE_CACHE -> OfflineCacheSubScreen(
                state = state,
                viewModel = viewModel,
                onBack = { viewModel.navigateBackSubPage() },
                modifier = modifier
            )

            ProfileSubPage.ROM_KEEPALIVE -> RomKeepAliveSubScreen(
                state = state,
                batteryIgnored = batteryIgnored,
                notifAllowed = notifAllowed,
                viewModel = viewModel,
                onBack = { viewModel.navigateBackSubPage() },
                onShowHint = onShowHint,
                modifier = modifier
            )

            ProfileSubPage.TRASH_CENTER -> TrashCenterScreen(
                drives = drives,
                apiClient = apiClient,
                onBack = { viewModel.navigateBackSubPage() },
                onOpenDeleteSettings = { viewModel.pushSubPage(ProfileSubPage.PROXY_AND_DRIVES) },
                onVaultLocked = onCoreVaultLocked,
                onDataMutated = onDrivesMutated,
                onFeedback = onShowHint,
                modifier = modifier
            )

            ProfileSubPage.LAN_PAIRING -> LanPairingSubScreen(
                state = state,
                viewModel = viewModel,
                onBack = { viewModel.navigateBackSubPage() },
                onShowHint = onShowHint,
                modifier = modifier
            )

            ProfileSubPage.SYNC_MOUNT -> SyncMountScreen(
                apiClient = apiClient,
                initialUri = pendingSyncMountUri,
                onConsumeInitialUri = onConsumePendingSyncMountUri,
                onBack = { viewModel.navigateBackSubPage() },
                onVaultLocked = onCoreVaultLocked,
                onDrivesSynced = {
                    viewModel.refreshOverview()
                    onDrivesMutated()
                },
                onFeedback = onShowHint,
                modifier = modifier
            )

            ProfileSubPage.LOCAL_MOUNT -> LocalMountCenterScreen(
                apiClient = apiClient,
                onBack = { viewModel.navigateBackSubPage() },
                onOpenSystemFiles = onOpenSystemFiles,
                onVaultLocked = onCoreVaultLocked,
                onDrivesMutated = {
                    viewModel.refreshOverview()
                    onDrivesMutated()
                },
                onFeedback = onShowHint,
                modifier = modifier
            )

            ProfileSubPage.PROXY_AND_DRIVES -> ProxyAndDrivesSubScreen(
                state = state,
                drives = drives,
                viewModel = viewModel,
                onBack = { viewModel.navigateBackSubPage() },
                modifier = modifier
            )

            ProfileSubPage.OP_LOGS -> OpLogsSubScreen(
                state = state,
                viewModel = viewModel,
                onBack = { viewModel.navigateBackSubPage() },
                modifier = modifier
            )

            ProfileSubPage.FOLDER_DIFF -> FolderDiffScreen(
                drives = drives,
                apiClient = apiClient,
                initialLeftCloud = state.initialDiffCloudTarget,
                onConsumeInitialTarget = { viewModel.consumeInitialDiffTarget() },
                onBack = { viewModel.navigateBackSubPage() },
                onVaultLocked = onCoreVaultLocked,
                onTransfersQueued = onDrivesMutated,
                onFeedback = onShowHint,
                modifier = modifier
            )

            ProfileSubPage.TWO_WAY_SYNC -> TwoWaySyncScreen(
                drives = drives,
                apiClient = apiClient,
                onBack = { viewModel.navigateBackSubPage() },
                onVaultLocked = onCoreVaultLocked,
                onDataMutated = {
                    viewModel.refreshOverview()
                    onDrivesMutated()
                },
                onFeedback = onShowHint,
                modifier = modifier
            )

            ProfileSubPage.ONE_WAY_BACKUP -> OneWayBackupScreen(
                drives = drives,
                apiClient = apiClient,
                onBack = { viewModel.navigateBackSubPage() },
                onVaultLocked = onCoreVaultLocked,
                onDataMutated = {
                    viewModel.refreshOverview()
                    onDrivesMutated()
                },
                onFeedback = onShowHint,
                modifier = modifier
            )

            ProfileSubPage.DEDUPE_CLEANUP -> DedupeCleanupScreen(
                drives = drives,
                apiClient = apiClient,
                onBack = { viewModel.navigateBackSubPage() },
                onOpenDeleteSettings = { viewModel.pushSubPage(ProfileSubPage.PROXY_AND_DRIVES) },
                onVaultLocked = onCoreVaultLocked,
                onDataMutated = onDrivesMutated,
                onFeedback = onShowHint,
                modifier = modifier
            )

            ProfileSubPage.AUTO_RULES -> AutoRulesScreen(
                drives = drives,
                apiClient = apiClient,
                onBack = { viewModel.navigateBackSubPage() },
                onVaultLocked = onCoreVaultLocked,
                onDataMutated = {
                    viewModel.refreshOverview()
                    onDrivesMutated()
                },
                onFeedback = onShowHint,
                modifier = modifier
            )

            ProfileSubPage.UNION_POOLS -> UnionPoolsScreen(
                drives = drives,
                apiClient = apiClient,
                onBack = { viewModel.navigateBackSubPage() },
                onVaultLocked = onCoreVaultLocked,
                onDataMutated = {
                    viewModel.refreshOverview()
                    onDrivesMutated()
                },
                onFeedback = onShowHint,
                modifier = modifier
            )

            ProfileSubPage.MIGRATION_BACKUP -> MigrationBackupScreen(
                apiClient = apiClient,
                onBack = { viewModel.navigateBackSubPage() },
                onVaultLocked = onCoreVaultLocked,
                onDrivesMutated = {
                    viewModel.refreshOverview()
                    onDrivesMutated()
                },
                onFeedback = onShowHint,
                modifier = modifier
            )
        }
    }

    if (state.showMasterPasswordSheet) {
        MasterPasswordSheet(
            hasMasterPassword = vaultStatus.hasMasterPassword,
            isSaving = state.isSavingMasterPassword,
            errorMessage = state.masterPasswordError,
            onDismiss = { viewModel.setShowMasterPasswordSheet(false) },
            onSubmit = { action, cur, next, confirm ->
                viewModel.submitMasterPassword(
                    action = action,
                    currentPwd = cur,
                    newPwd = next,
                    confirmPwd = confirm,
                    onPasswordInvalidated = { BiometricVaultHelper.clear(context) }
                )
            },
            onVerifyPasswordForBiometric = { pwd, onVerified, onError ->
                viewModel.verifyMasterPasswordForBiometric(pwd, onVerified, onError)
            },
            onShowHint = onShowHint,
            onLockVault = {
                viewModel.setShowMasterPasswordSheet(false)
                onLockVault()
            }
        )
    }

    if (state.showDirectLinkRiskDialog) {
        AlertDialog(
            onDismissRequest = { viewModel.dismissDirectLinkRiskDialog() },
            title = { Text("开启免转存直链风险提示") },
            text = {
                Text("提取免转存直链可能涉及第三方网盘服务条款限制。请确认您仅对合法拥有访问权限的资源使用本功能，且已了解相关风险。")
            },
            confirmButton = {
                Button(onClick = { viewModel.confirmDirectLinkRiskAndFetch() }) {
                    Text("我已了解并开启")
                }
            },
            dismissButton = {
                TextButton(onClick = { viewModel.dismissDirectLinkRiskDialog() }) {
                    Text("取消")
                }
            }
        )
    }
}

@Composable
private fun ProfileSectionHeader(title: String) {
    Text(
        text = title,
        style = MaterialTheme.typography.titleSmall,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
        modifier = Modifier.padding(start = 4.dp, top = 4.dp, bottom = 2.dp)
    )
}

@Composable
private fun ProfileMainContent(
    state: ProfileUiState,
    vaultStatus: VaultStatusDto,
    preflight: PreflightResponseDto?,
    uiPrefs: UiPreferences,
    plainCacheBytes: Long,
    cryptCacheBytes: Long,
    batteryIgnored: Boolean,
    onOpenSubPage: (ProfileSubPage) -> Unit,
    onOpenMasterPassword: () -> Unit,
    onThemeModeChange: (ThemeMode) -> Unit,
    onDynamicColorChange: (Boolean) -> Unit,
    onOpenSystemFiles: () -> Unit,
    onClearAllCache: () -> Unit,
    onLockVault: () -> Unit,
    onCheckUpdate: () -> Unit,
    onShowHint: (String) -> Unit,
    modifier: Modifier = Modifier
) {
    val context = LocalContext.current
    val semantic = MaterialTheme.semanticColors
    val appVer = preflight?.appVersion?.takeIf { it.isNotBlank() } ?: vaultStatus.appVersion.ifBlank { "2.30.0" }
    val versionSubtitle = formatConsumerAppVersion(appVer)

    LazyColumn(
        modifier = modifier.fillMaxSize(),
        contentPadding = PaddingValues(horizontal = 16.dp, vertical = 12.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp)
    ) {
        // 顶部状态总览卡
        item(key = "profile_header") {
            RockPanSurfaceCard(shape = MaterialTheme.shapes.large) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(16.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    SemanticIconBadge(
                        icon = Icons.Outlined.Shield,
                        tint = MaterialTheme.colorScheme.primary,
                        containerColor = MaterialTheme.colorScheme.primaryContainer,
                        sizeDp = 50,
                        iconSizeDp = 26
                    )
                    Spacer(modifier = Modifier.width(14.dp))
                    Column(modifier = Modifier.weight(1f)) {
                        Text("RockPan", style = MaterialTheme.typography.titleLarge)
                        Text(
                            text = versionSubtitle,
                            style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle),
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                        Spacer(modifier = Modifier.height(6.dp))
                        Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                            Surface(
                                shape = RoundedCornerShape(999.dp),
                                color = if (vaultStatus.hasMasterPassword) {
                                    semantic.successContainer
                                } else {
                                    MaterialTheme.colorScheme.surfaceContainerHigh
                                }
                            ) {
                                Text(
                                    text = if (vaultStatus.hasMasterPassword) "保险箱已保护" else "本机加密",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = if (vaultStatus.hasMasterPassword) {
                                        semantic.onSuccessContainer
                                    } else {
                                        MaterialTheme.colorScheme.onSurfaceVariant
                                    },
                                    modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp)
                                )
                            }
                            Surface(
                                shape = RoundedCornerShape(999.dp),
                                color = if (batteryIgnored) {
                                    semantic.infoContainer
                                } else {
                                    semantic.warningContainer
                                }
                            ) {
                                Text(
                                    text = if (batteryIgnored) "后台保活已开" else "后台受限",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = if (batteryIgnored) {
                                        semantic.onInfoContainer
                                    } else {
                                        semantic.onWarningContainer
                                    },
                                    modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp)
                                )
                            }
                        }
                    }
                    if (vaultStatus.hasMasterPassword) {
                        IconButton(onClick = onLockVault) {
                            Icon(
                                imageVector = Icons.Outlined.Lock,
                                contentDescription = "立即锁定保险箱",
                                tint = MaterialTheme.colorScheme.primary
                            )
                        }
                    }
                }
            }
        }

        // 分组 1：常用功能
        item(key = "section_daily_header") {
            ProfileSectionHeader("常用功能")
        }
        item(key = "section_daily_card") {
            RockPanSurfaceCard(shape = MaterialTheme.shapes.large) {
                Column {
                    ListItem(
                        headlineContent = { Text("本地挂载中心") },
                        supportingContent = { Text("系统文件 / 本机 WebDAV / 局域网与 Root 挂载") },
                        leadingContent = {
                            SemanticIconBadge(
                                icon = Icons.Outlined.Storage,
                                tint = semantic.success,
                                containerColor = semantic.successContainer
                            )
                        },
                        trailingContent = { Icon(Icons.Outlined.ChevronRight, contentDescription = null) },
                        modifier = Modifier.clickable { onOpenSubPage(ProfileSubPage.LOCAL_MOUNT) }
                    )
                    HorizontalDivider(
                        modifier = Modifier.padding(start = 64.dp),
                        color = MaterialTheme.colorScheme.outlineVariant
                    )
                    ListItem(
                        headlineContent = { Text("离线缓存") },
                        supportingContent = {
                            Text(
                                "${state.offlineItems.size} 项 · ${formatByteSize(state.offlineUsedBytes)} / ${formatByteSize(state.offlineCapBytes)}",
                                style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle)
                            )
                        },
                        leadingContent = {
                            SemanticIconBadge(
                                icon = Icons.Outlined.OfflinePin,
                                tint = semantic.info,
                                containerColor = semantic.infoContainer
                            )
                        },
                        trailingContent = { Icon(Icons.Outlined.ChevronRight, contentDescription = null) },
                        modifier = Modifier.clickable { onOpenSubPage(ProfileSubPage.OFFLINE_CACHE) }
                    )
                    HorizontalDivider(
                        modifier = Modifier.padding(start = 64.dp),
                        color = MaterialTheme.colorScheme.outlineVariant
                    )
                    ListItem(
                        headlineContent = { Text("分享解析") },
                        supportingContent = {
                            Text(
                                if (state.tempMounts.isNotEmpty()) {
                                    "已挂载 ${state.tempMounts.size} 个临时分享"
                                } else {
                                    "夸克 / UC 链接免转存、提直链与 7 天临时挂载"
                                }
                            )
                        },
                        leadingContent = {
                            SemanticIconBadge(
                                icon = Icons.Outlined.Link,
                                tint = semantic.video,
                                containerColor = semantic.videoContainer
                            )
                        },
                        trailingContent = { Icon(Icons.Outlined.ChevronRight, contentDescription = null) },
                        modifier = Modifier.clickable { onOpenSubPage(ProfileSubPage.SHARE_PARSER) }
                    )
                    HorizontalDivider(
                        modifier = Modifier.padding(start = 64.dp),
                        color = MaterialTheme.colorScheme.outlineVariant
                    )
                    ListItem(
                        headlineContent = { Text("多端扫码同步") },
                        supportingContent = { Text("桌面 / 手机 / 电视加密互传与一键挂载") },
                        leadingContent = {
                            SemanticIconBadge(
                                icon = Icons.Outlined.QrCodeScanner,
                                tint = MaterialTheme.colorScheme.primary,
                                containerColor = MaterialTheme.colorScheme.primaryContainer
                            )
                        },
                        trailingContent = { Icon(Icons.Outlined.ChevronRight, contentDescription = null) },
                        modifier = Modifier.clickable { onOpenSubPage(ProfileSubPage.SYNC_MOUNT) }
                    )
                    HorizontalDivider(
                        modifier = Modifier.padding(start = 64.dp),
                        color = MaterialTheme.colorScheme.outlineVariant
                    )
                    ListItem(
                        headlineContent = { Text("回收站") },
                        supportingContent = { Text("恢复误删文件与管理回收站记录") },
                        leadingContent = {
                            SemanticIconBadge(
                                icon = Icons.Outlined.DeleteOutline,
                                tint = semantic.archive,
                                containerColor = semantic.archiveContainer
                            )
                        },
                        trailingContent = { Icon(Icons.Outlined.ChevronRight, contentDescription = null) },
                        modifier = Modifier.clickable { onOpenSubPage(ProfileSubPage.TRASH_CENTER) }
                    )
                }
            }
        }

        // 分组 2：保险箱与外观
        item(key = "section_security_header") {
            ProfileSectionHeader("保险箱与外观")
        }
        item(key = "section_security_card") {
            RockPanSurfaceCard(shape = MaterialTheme.shapes.large) {
                Column {
                    ListItem(
                        headlineContent = { Text("保险箱与安全解锁") },
                        supportingContent = {
                            Text(
                                if (vaultStatus.hasMasterPassword) {
                                    "已开启主密码 · 支持生物识别解锁与立即锁定"
                                } else {
                                    "设置主密码并启用指纹 / 面容解锁"
                                }
                            )
                        },
                        leadingContent = {
                            SemanticIconBadge(
                                icon = Icons.Outlined.Security,
                                tint = semantic.code,
                                containerColor = semantic.codeContainer
                            )
                        },
                        trailingContent = { Icon(Icons.Outlined.ChevronRight, contentDescription = null) },
                        modifier = Modifier.clickable(onClick = onOpenMasterPassword)
                    )
                    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                    Column(
                        modifier = Modifier.padding(horizontal = 16.dp, vertical = 14.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp)
                    ) {
                        Text("外观主题", style = MaterialTheme.typography.titleSmall)
                        SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                            val options = listOf(
                                ThemeMode.SYSTEM to "跟随系统",
                                ThemeMode.LIGHT to "浅色",
                                ThemeMode.DARK to "深色"
                            )
                            options.forEachIndexed { index, (mode, label) ->
                                SegmentedButton(
                                    shape = SegmentedButtonDefaults.itemShape(
                                        index = index,
                                        count = options.size
                                    ),
                                    onClick = { onThemeModeChange(mode) },
                                    selected = uiPrefs.themeMode == mode
                                ) {
                                    Text(label, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                }
                            }
                        }
                        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.SpaceBetween
                            ) {
                                Text("跟随壁纸动态取色", style = MaterialTheme.typography.bodyMedium)
                                Switch(
                                    checked = uiPrefs.dynamicColorEnabled,
                                    onCheckedChange = onDynamicColorChange
                                )
                            }
                        }
                    }
                    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                    ListItem(
                        headlineContent = { Text("预览与缩略图缓存") },
                        supportingContent = {
                            Text(
                                "普通 ${formatByteSize(plainCacheBytes)} · 私密 ${formatByteSize(cryptCacheBytes)}",
                                style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle)
                            )
                        },
                        leadingContent = {
                            SemanticIconBadge(
                                icon = Icons.Outlined.CleaningServices,
                                tint = semantic.other,
                                containerColor = semantic.otherContainer
                            )
                        },
                        trailingContent = {
                            TextButton(onClick = onClearAllCache) {
                                Text("清空")
                            }
                        }
                    )
                    HorizontalDivider(
                        modifier = Modifier.padding(start = 64.dp),
                        color = MaterialTheme.colorScheme.outlineVariant
                    )
                    ListItem(
                        headlineContent = { Text("系统文件管理器 (SAF)") },
                        leadingContent = {
                            SemanticIconBadge(
                                icon = Icons.Outlined.FolderOpen,
                                tint = semantic.folder,
                                containerColor = semantic.folderContainer
                            )
                        },
                        trailingContent = {
                            TextButton(onClick = onOpenSystemFiles) {
                                Text("打开")
                            }
                        }
                    )
                }
            }
        }

        // 分组 3：高级工具箱与关于
        item(key = "section_advanced_header") {
            ProfileSectionHeader("进阶与关于")
        }
        item(key = "section_toolbox_entry") {
            RockPanSurfaceCard(shape = MaterialTheme.shapes.large) {
                ListItem(
                    headlineContent = { Text("高级工具箱") },
                    supportingContent = { Text("目录对比、同步备份、去重整理、合并池、配置迁移与网络运维") },
                    leadingContent = {
                        SemanticIconBadge(
                            icon = Icons.Outlined.Build,
                            tint = semantic.document,
                            containerColor = semantic.documentContainer
                        )
                    },
                    trailingContent = { Icon(Icons.Outlined.ChevronRight, contentDescription = null) },
                    modifier = Modifier.clickable { onOpenSubPage(ProfileSubPage.ADVANCED_TOOLBOX) }
                )
            }
        }

        // 关于与版本更新
        item(key = "section_about_update") {
            val upd = state.updateCheckResult
            val lastVer = upd?.latestVersion?.ifBlank { state.updateSettings?.lastLatestVersion.orEmpty() }.orEmpty()
            val releaseUrl = upd?.releaseUrl?.ifBlank { state.updateSettings?.lastReleaseUrl.orEmpty() }.orEmpty()
            RockPanSurfaceCard(shape = MaterialTheme.shapes.large) {
                Column(
                    modifier = Modifier.padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp)
                ) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        SemanticIconBadge(
                            icon = Icons.Outlined.SystemUpdate,
                            tint = MaterialTheme.colorScheme.primary,
                            containerColor = MaterialTheme.colorScheme.primaryContainer
                        )
                        Spacer(modifier = Modifier.width(12.dp))
                        Column(modifier = Modifier.weight(1f)) {
                            Text("关于与版本更新", style = MaterialTheme.typography.titleMedium)
                            Text(
                                text = versionSubtitle +
                                    if (lastVer.isNotBlank() && upd?.hasUpdate == true) " · 新版 $lastVer" else "",
                                style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle),
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }
                    }
                    if (!state.updateError.isNullOrBlank()) {
                        Text(
                            text = state.updateError,
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.error
                        )
                    } else if (upd != null) {
                        Text(
                            text = upd.message.ifBlank { if (upd.hasUpdate) "发现新版本 $lastVer" else "当前已是最新版本" },
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                        if (upd.hasUpdate && upd.releaseNotes.isNotBlank()) {
                            Surface(
                                shape = MaterialTheme.shapes.small,
                                color = MaterialTheme.colorScheme.surfaceContainerLow,
                                modifier = Modifier.fillMaxWidth()
                            ) {
                                Text(
                                    text = upd.releaseNotes.trim(),
                                    style = MaterialTheme.typography.bodySmall,
                                    maxLines = 6,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.padding(10.dp)
                                )
                            }
                        }
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedButton(
                            enabled = !state.isCheckingUpdate,
                            onClick = onCheckUpdate,
                            shape = MaterialTheme.shapes.small
                        ) {
                            if (state.isCheckingUpdate) {
                                CircularProgressIndicator(strokeWidth = 2.dp, modifier = Modifier.size(16.dp))
                                Spacer(modifier = Modifier.width(6.dp))
                            }
                            Text("检查新版本")
                        }
                        if (upd?.hasUpdate == true && isSafeHttpsUpdateUrl(releaseUrl)) {
                            Button(
                                onClick = {
                                    val intent = Intent(Intent.ACTION_VIEW, Uri.parse(releaseUrl))
                                    if (runCatching { context.startActivity(intent) }.isFailure) {
                                        onShowHint("无法打开系统浏览器，请手动访问 GitHub Releases")
                                    }
                                },
                                shape = MaterialTheme.shapes.small
                            ) {
                                Text("前往下载")
                            }
                        }
                    }
                }
            }
        }
    }
}

/**
 * 高级工具箱子页：统一收纳 11 项专业运维、同步、清理与迁移工具，保持「我的」主页清爽轻盈。
 */
@Composable
private fun AdvancedToolboxSubScreen(
    state: ProfileUiState,
    batteryIgnored: Boolean,
    onOpenTool: (ProfileSubPage) -> Unit,
    onBack: () -> Unit,
    showBackButton: Boolean = true,
    modifier: Modifier = Modifier
) {
    val semantic = MaterialTheme.semanticColors

    LazyColumn(
        modifier = modifier.fillMaxSize(),
        contentPadding = PaddingValues(horizontal = 16.dp, vertical = 12.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp)
    ) {
        item(key = "toolbox_topbar") {
            Row(verticalAlignment = Alignment.CenterVertically) {
                if (showBackButton) {
                    IconButton(onClick = onBack) {
                        Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "返回")
                    }
                }
                Text("高级工具箱", style = MaterialTheme.typography.titleLarge)
            }
        }

        // 1. 同步与备份
        item(key = "toolbox_sync_header") {
            ProfileSectionHeader("同步与备份")
        }
        item(key = "toolbox_sync_card") {
            RockPanSurfaceCard(shape = MaterialTheme.shapes.large) {
                Column {
                    ListItem(
                        headlineContent = { Text("目录差异对比") },
                        supportingContent = { Text("云端 / 本机目录递归比对与补齐") },
                        leadingContent = {
                            SemanticIconBadge(
                                icon = Icons.AutoMirrored.Outlined.CompareArrows,
                                tint = semantic.info,
                                containerColor = semantic.infoContainer
                            )
                        },
                        trailingContent = { Icon(Icons.Outlined.ChevronRight, contentDescription = null) },
                        modifier = Modifier.clickable { onOpenTool(ProfileSubPage.FOLDER_DIFF) }
                    )
                    HorizontalDivider(
                        modifier = Modifier.padding(start = 64.dp),
                        color = MaterialTheme.colorScheme.outlineVariant
                    )
                    ListItem(
                        headlineContent = { Text("双向同步") },
                        supportingContent = {
                            Text(
                                if (state.syncPairsCount > 0) "已配置 ${state.syncPairsCount} 条规则"
                                else "三方基线双向同步与冲突裁决"
                            )
                        },
                        leadingContent = {
                            SemanticIconBadge(
                                icon = Icons.Outlined.Sync,
                                tint = semantic.success,
                                containerColor = semantic.successContainer
                            )
                        },
                        trailingContent = { Icon(Icons.Outlined.ChevronRight, contentDescription = null) },
                        modifier = Modifier.clickable { onOpenTool(ProfileSubPage.TWO_WAY_SYNC) }
                    )
                    HorizontalDivider(
                        modifier = Modifier.padding(start = 64.dp),
                        color = MaterialTheme.colorScheme.outlineVariant
                    )
                    ListItem(
                        headlineContent = { Text("单向增量备份") },
                        supportingContent = {
                            Text(
                                if (state.backupJobsCount > 0) "已配置 ${state.backupJobsCount} 条任务"
                                else "本机 / 云盘增量备份与摘要校验"
                            )
                        },
                        leadingContent = {
                            SemanticIconBadge(
                                icon = Icons.Outlined.Backup,
                                tint = semantic.document,
                                containerColor = semantic.documentContainer
                            )
                        },
                        trailingContent = { Icon(Icons.Outlined.ChevronRight, contentDescription = null) },
                        modifier = Modifier.clickable { onOpenTool(ProfileSubPage.ONE_WAY_BACKUP) }
                    )
                }
            }
        }

        // 2. 整理与编排
        item(key = "toolbox_org_header") {
            ProfileSectionHeader("整理与编排")
        }
        item(key = "toolbox_org_card") {
            RockPanSurfaceCard(shape = MaterialTheme.shapes.large) {
                Column {
                    ListItem(
                        headlineContent = { Text("跨盘去重与空目录") },
                        supportingContent = { Text("重复文件查重与实盘空目录清理") },
                        leadingContent = {
                            SemanticIconBadge(
                                icon = Icons.Outlined.CleaningServices,
                                tint = semantic.archive,
                                containerColor = semantic.archiveContainer
                            )
                        },
                        trailingContent = { Icon(Icons.Outlined.ChevronRight, contentDescription = null) },
                        modifier = Modifier.clickable { onOpenTool(ProfileSubPage.DEDUPE_CLEANUP) }
                    )
                    HorizontalDivider(
                        modifier = Modifier.padding(start = 64.dp),
                        color = MaterialTheme.colorScheme.outlineVariant
                    )
                    ListItem(
                        headlineContent = { Text("自动整理规则") },
                        supportingContent = {
                            Text(
                                if (state.autoRulesCount > 0) "已配置 ${state.autoRulesCount} 条规则"
                                else "按扩展名、正则与体积自动归档"
                            )
                        },
                        leadingContent = {
                            SemanticIconBadge(
                                icon = Icons.Outlined.AutoFixHigh,
                                tint = semantic.video,
                                containerColor = semantic.videoContainer
                            )
                        },
                        trailingContent = { Icon(Icons.Outlined.ChevronRight, contentDescription = null) },
                        modifier = Modifier.clickable { onOpenTool(ProfileSubPage.AUTO_RULES) }
                    )
                    HorizontalDivider(
                        modifier = Modifier.padding(start = 64.dp),
                        color = MaterialTheme.colorScheme.outlineVariant
                    )
                    ListItem(
                        headlineContent = { Text("合并池编排") },
                        supportingContent = {
                            Text(
                                if (state.unionPoolsCount > 0) "已创建 ${state.unionPoolsCount} 个合并池"
                                else "聚合多盘容量与读写分配策略"
                            )
                        },
                        leadingContent = {
                            SemanticIconBadge(
                                icon = Icons.Outlined.Layers,
                                tint = MaterialTheme.colorScheme.primary,
                                containerColor = MaterialTheme.colorScheme.primaryContainer
                            )
                        },
                        trailingContent = { Icon(Icons.Outlined.ChevronRight, contentDescription = null) },
                        modifier = Modifier.clickable { onOpenTool(ProfileSubPage.UNION_POOLS) }
                    )
                    HorizontalDivider(
                        modifier = Modifier.padding(start = 64.dp),
                        color = MaterialTheme.colorScheme.outlineVariant
                    )
                    ListItem(
                        headlineContent = { Text("配置迁移 (.rpbak)") },
                        supportingContent = { Text("强加密导出与导入全部账号与规则") },
                        leadingContent = {
                            SemanticIconBadge(
                                icon = Icons.Outlined.Archive,
                                tint = semantic.folder,
                                containerColor = semantic.folderContainer
                            )
                        },
                        trailingContent = { Icon(Icons.Outlined.ChevronRight, contentDescription = null) },
                        modifier = Modifier.clickable { onOpenTool(ProfileSubPage.MIGRATION_BACKUP) }
                    )
                }
            }
        }

        // 3. 网络与运维
        item(key = "toolbox_ops_header") {
            ProfileSectionHeader("网络与运维")
        }
        item(key = "toolbox_ops_card") {
            RockPanSurfaceCard(shape = MaterialTheme.shapes.large) {
                Column {
                    ListItem(
                        headlineContent = { Text("局域网配对") },
                        supportingContent = {
                            Text(
                                if (state.pairedPeers.isNotEmpty()) "已配对 ${state.pairedPeers.size} 台设备"
                                else "与桌面端互连挂载"
                            )
                        },
                        leadingContent = {
                            SemanticIconBadge(
                                icon = Icons.Outlined.Devices,
                                tint = semantic.image,
                                containerColor = semantic.imageContainer
                            )
                        },
                        trailingContent = { Icon(Icons.Outlined.ChevronRight, contentDescription = null) },
                        modifier = Modifier.clickable { onOpenTool(ProfileSubPage.LAN_PAIRING) }
                    )
                    HorizontalDivider(
                        modifier = Modifier.padding(start = 64.dp),
                        color = MaterialTheme.colorScheme.outlineVariant
                    )
                    ListItem(
                        headlineContent = { Text("代理与网盘高级设置") },
                        supportingContent = {
                            val pxText = if (state.globalProxy?.enabled == true) "全局代理已启用" else "当前直连"
                            Text("$pxText · 场景预设与删除保护")
                        },
                        leadingContent = {
                            SemanticIconBadge(
                                icon = Icons.Outlined.Tune,
                                tint = semantic.other,
                                containerColor = semantic.otherContainer
                            )
                        },
                        trailingContent = { Icon(Icons.Outlined.ChevronRight, contentDescription = null) },
                        modifier = Modifier.clickable { onOpenTool(ProfileSubPage.PROXY_AND_DRIVES) }
                    )
                    HorizontalDivider(
                        modifier = Modifier.padding(start = 64.dp),
                        color = MaterialTheme.colorScheme.outlineVariant
                    )
                    ListItem(
                        headlineContent = { Text("操作日志") },
                        supportingContent = { Text("查看传输、文件操作记录与失败重试") },
                        leadingContent = {
                            SemanticIconBadge(
                                icon = Icons.Outlined.History,
                                tint = semantic.code,
                                containerColor = semantic.codeContainer
                            )
                        },
                        trailingContent = { Icon(Icons.Outlined.ChevronRight, contentDescription = null) },
                        modifier = Modifier.clickable { onOpenTool(ProfileSubPage.OP_LOGS) }
                    )
                    HorizontalDivider(
                        modifier = Modifier.padding(start = 64.dp),
                        color = MaterialTheme.colorScheme.outlineVariant
                    )
                    ListItem(
                        headlineContent = { Text("保活引导") },
                        supportingContent = {
                            val vendor = state.matchedRomGuide?.displayName?.ifBlank { "当前机型" } ?: "当前机型"
                            Text("$vendor · ${if (batteryIgnored) "已加入白名单" else "建议优化防止断流"}")
                        },
                        leadingContent = {
                            SemanticIconBadge(
                                icon = Icons.Outlined.BatteryChargingFull,
                                tint = semantic.warning,
                                containerColor = semantic.warningContainer
                            )
                        },
                        trailingContent = { Icon(Icons.Outlined.ChevronRight, contentDescription = null) },
                        modifier = Modifier.clickable { onOpenTool(ProfileSubPage.ROM_KEEPALIVE) }
                    )
                }
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun ShareParserSubScreen(
    state: ProfileUiState,
    drives: List<DriveEntityDto>,
    viewModel: ProfileViewModel,
    onBack: () -> Unit,
    onOpenTempShareDrive: (String) -> Unit,
    onShowHint: (String) -> Unit,
    showBackButton: Boolean = true,
    modifier: Modifier = Modifier
) {
    val clipboard = LocalClipboardManager.current
    val detectedProvider = state.shareDetected?.provider.orEmpty()
    val matchedAccounts = remember(drives, detectedProvider) {
        matchingShareAccounts(drives, detectedProvider)
    }
    var accountMenuOpen by remember { mutableStateOf(false) }

    LaunchedEffect(matchedAccounts) {
        val cur = state.selectedShareAccountId
        if (matchedAccounts.isNotEmpty() && matchedAccounts.none { it.id == cur }) {
            viewModel.updateShareForm { it.copy(selectedShareAccountId = matchedAccounts.first().id) }
        }
    }

    LazyColumn(
        modifier = modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        item {
            Row(verticalAlignment = Alignment.CenterVertically) {
                if (showBackButton) {
                    IconButton(onClick = onBack) {
                        Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "返回")
                    }
                }
                Text("分享链接免转存解析", style = MaterialTheme.typography.titleLarge)
            }
        }

        item {
            Card(
                shape = RoundedCornerShape(18.dp),
                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
            ) {
                Column(
                    modifier = Modifier.padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp)
                ) {
                    OutlinedTextField(
                        value = state.shareInput,
                        onValueChange = { v -> viewModel.updateShareForm { it.copy(shareInput = v, shareError = null) } },
                        label = { Text("粘贴网盘分享链接或口令文案") },
                        minLines = 2,
                        maxLines = 4,
                        trailingIcon = {
                            IconButton(onClick = {
                                val clipText = clipboard.getText()?.text.orEmpty()
                                if (clipText.isNotBlank()) {
                                    viewModel.updateShareForm { it.copy(shareInput = clipText, shareError = null) }
                                } else {
                                    onShowHint("剪贴板为空")
                                }
                            }) {
                                Icon(Icons.Outlined.ContentPaste, contentDescription = "从剪贴板粘贴")
                            }
                        },
                        modifier = Modifier.fillMaxWidth()
                    )
                    OutlinedTextField(
                        value = state.sharePasscode,
                        onValueChange = { v -> viewModel.updateShareForm { it.copy(sharePasscode = v) } },
                        label = { Text("提取码（可选）") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth()
                    )
                    Button(
                        onClick = { viewModel.parseShareRoot() },
                        enabled = !state.isParsingShare,
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        if (state.isParsingShare) {
                            CircularProgressIndicator(
                                color = MaterialTheme.colorScheme.onPrimary,
                                strokeWidth = 2.dp,
                                modifier = Modifier.size(18.dp)
                            )
                            Spacer(modifier = Modifier.width(8.dp))
                        }
                        Text("解析分享内容")
                    }
                    if (!state.shareError.isNullOrBlank()) {
                        Text(
                            text = state.shareError,
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.error
                        )
                    }
                }
            }
        }

        // 直链提取结果卡
        if (!state.extractedDirectUrl.isNullOrBlank()) {
            item {
                Surface(
                    shape = RoundedCornerShape(16.dp),
                    color = MaterialTheme.colorScheme.secondaryContainer,
                    modifier = Modifier.fillMaxWidth()
                ) {
                    Column(
                        modifier = Modifier.padding(14.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp)
                    ) {
                        Text(
                            "已提取直链：${formatMiddleEllipsis(state.extractedDirectFileName, 26)}",
                            style = MaterialTheme.typography.labelLarge
                        )
                        Text(
                            state.extractedDirectUrl,
                            style = MaterialTheme.typography.bodySmall,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis
                        )
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            Button(onClick = {
                                clipboard.setText(AnnotatedString(state.extractedDirectUrl))
                                onShowHint("已复制直链地址")
                            }) {
                                Icon(Icons.Outlined.ContentCopy, contentDescription = null, modifier = Modifier.size(16.dp))
                                Spacer(modifier = Modifier.width(6.dp))
                                Text("复制直链")
                            }
                            TextButton(onClick = { viewModel.clearExtractedDirectUrl() }) {
                                Text("收起")
                            }
                        }
                    }
                }
            }
        }

        // 解析结果列表
        if (state.shareSessionId.isNotBlank()) {
            item {
                Card(
                    shape = RoundedCornerShape(18.dp),
                    colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
                ) {
                    Column(
                        modifier = Modifier.padding(16.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp)
                    ) {
                        Text(
                            text = state.shareTitle.ifBlank { "分享内容" },
                            style = MaterialTheme.typography.titleMedium
                        )
                        if (matchedAccounts.isNotEmpty()) {
                            val selectedAcc = matchedAccounts.firstOrNull { it.id == state.selectedShareAccountId }
                                ?: matchedAccounts.first()
                            ExposedDropdownMenuBox(
                                expanded = accountMenuOpen,
                                onExpandedChange = { accountMenuOpen = !accountMenuOpen }
                            ) {
                                OutlinedTextField(
                                    value = selectedAcc.name.ifBlank { selectedAcc.driverTitle },
                                    onValueChange = {},
                                    readOnly = true,
                                    label = { Text("用于转存 / 直链的账号") },
                                    trailingIcon = { ExposedDropdownMenuDefaults.TrailingIcon(expanded = accountMenuOpen) },
                                    modifier = Modifier
                                        .menuAnchor(MenuAnchorType.PrimaryNotEditable)
                                        .fillMaxWidth()
                                )
                                ExposedDropdownMenu(
                                    expanded = accountMenuOpen,
                                    onDismissRequest = { accountMenuOpen = false }
                                ) {
                                    matchedAccounts.forEach { acc ->
                                        DropdownMenuItem(
                                            text = { Text(acc.name.ifBlank { acc.driverTitle }) },
                                            onClick = {
                                                accountMenuOpen = false
                                                viewModel.updateShareForm { it.copy(selectedShareAccountId = acc.id) }
                                            }
                                        )
                                    }
                                }
                            }
                        } else if (detectedProvider.isNotBlank()) {
                            Text(
                                "尚未添加 $detectedProvider 账号，仅可浏览列表；添加账号后可转存、提直链或临时挂载。",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }

                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            Button(
                                onClick = { viewModel.saveSelectedShareToCloud() },
                                enabled = !state.isMutatingShare && state.selectedShareFids.isNotEmpty() && matchedAccounts.isNotEmpty(),
                                modifier = Modifier.weight(1f)
                            ) {
                                Text("转存 (${state.selectedShareFids.size})")
                            }
                            if (state.shareDetected?.supportsTempMount == true) {
                                OutlinedButton(
                                    onClick = { viewModel.createTempShareMount() },
                                    enabled = !state.isMutatingShare && matchedAccounts.isNotEmpty(),
                                    modifier = Modifier.weight(1f)
                                ) {
                                    Text("临时挂载 7 天")
                                }
                            }
                        }

                        if (state.shareDirStack.size > 1) {
                            TextButton(onClick = { viewModel.navigateShareUp() }) {
                                Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = null, modifier = Modifier.size(16.dp))
                                Spacer(modifier = Modifier.width(4.dp))
                                Text("返回上级（当前：${state.shareDirStack.last().second}）")
                            }
                        }

                        HorizontalDivider()

                        state.shareEntries.forEach { node ->
                            val checked = node.fid in state.selectedShareFids
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clickable {
                                        if (node.isDir) {
                                            viewModel.enterShareFolder(node)
                                        } else {
                                            viewModel.toggleShareFid(node.fid)
                                        }
                                    }
                                    .padding(vertical = 4.dp),
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Checkbox(
                                    checked = checked,
                                    onCheckedChange = { viewModel.toggleShareFid(node.fid) }
                                )
                                Icon(
                                    imageVector = if (node.isDir) Icons.Outlined.Folder else Icons.Outlined.CloudDownload,
                                    contentDescription = null,
                                    tint = MaterialTheme.colorScheme.primary,
                                    modifier = Modifier.size(20.dp)
                                )
                                Spacer(modifier = Modifier.width(8.dp))
                                Column(modifier = Modifier.weight(1f)) {
                                    Text(
                                        text = formatMiddleEllipsis(node.name, 26),
                                        style = MaterialTheme.typography.bodyMedium,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                    Text(
                                        text = if (node.isDir) "文件夹 · 点击进入" else formatByteSize(node.size),
                                        style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                                        color = MaterialTheme.colorScheme.onSurfaceVariant
                                    )
                                }
                                if (!node.isDir && state.shareDetected?.supportsDirectLink == true && matchedAccounts.isNotEmpty()) {
                                    TextButton(onClick = { viewModel.requestDirectLink(node) }) {
                                        Text("直链")
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }

        // 已挂载临时分享列表
        item {
            Text(
                "已挂载临时分享（${state.tempMounts.size}）",
                style = MaterialTheme.typography.titleSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant
            )
        }
        if (state.tempMounts.isEmpty()) {
            item {
                Text(
                    "暂无活跃的临时分享挂载。到期后（默认 7 天）本机核心会自动卸载清理。",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }
        } else {
            val nowSec = System.currentTimeMillis() / 1000L
            items(state.tempMounts, key = { it.id }) { m ->
                Card(
                    shape = RoundedCornerShape(16.dp),
                    colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
                ) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(14.dp),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Column(modifier = Modifier.weight(1f)) {
                            Text(
                                text = m.title.ifBlank { m.shareId },
                                style = MaterialTheme.typography.titleSmall,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis
                            )
                            Text(
                                text = "${m.provider} · ${formatTempMountRemainingDays(m.expiresAt, nowSec)}",
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }
                        if (m.id.isNotBlank()) {
                            TextButton(onClick = { onOpenTempShareDrive(m.id) }) {
                                Text("浏览")
                            }
                        }
                        IconButton(onClick = { viewModel.deleteTempShareMount(m.id) }) {
                            Icon(
                                Icons.Outlined.DeleteOutline,
                                contentDescription = "卸载临时分享",
                                tint = MaterialTheme.colorScheme.error
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun OfflineCacheSubScreen(
    state: ProfileUiState,
    viewModel: ProfileViewModel,
    onBack: () -> Unit,
    showBackButton: Boolean = true,
    modifier: Modifier = Modifier
) {
    val ratio = offlineCacheUsageRatio(state.offlineUsedBytes, state.offlineCapBytes)

    LazyColumn(
        modifier = modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        item {
            Row(verticalAlignment = Alignment.CenterVertically) {
                if (showBackButton) {
                    IconButton(onClick = onBack) {
                        Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "返回")
                    }
                }
                Text("星标离线缓存", style = MaterialTheme.typography.titleLarge)
            }
        }

        item {
            RockPanSurfaceCard(shape = MaterialTheme.shapes.large) {
                Column(
                    modifier = Modifier.padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp)
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Text("离线存储空间", style = MaterialTheme.typography.titleSmall)
                            InfoHelpButton(
                                title = "离线缓存说明",
                                summary = "超过上限时按最近最少使用（LRU）策略自动清理旧缓存。",
                                bullets = listOf(
                                    "遵循隐私隔离规范：加密区目录禁止明文离线落盘，仅缓存非加密常用文件。"
                                )
                            )
                        }
                        Text(
                            "${formatByteSize(state.offlineUsedBytes)} / ${formatByteSize(state.offlineCapBytes)}",
                            style = MaterialTheme.typography.labelLarge.merge(TabularNumberStyle),
                            color = MaterialTheme.colorScheme.primary
                        )
                    }
                    LinearProgressIndicator(
                        progress = { ratio },
                        modifier = Modifier
                            .fillMaxWidth()
                            .height(6.dp)
                    )
                    Button(
                        onClick = { viewModel.syncAllOfflineCache() },
                        enabled = !state.isSyncingOffline && state.offlineItems.isNotEmpty(),
                        shape = MaterialTheme.shapes.small,
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        if (state.isSyncingOffline) {
                            CircularProgressIndicator(
                                color = MaterialTheme.colorScheme.onPrimary,
                                strokeWidth = 2.dp,
                                modifier = Modifier.size(18.dp)
                            )
                            Spacer(modifier = Modifier.width(8.dp))
                            Text("正在同步离线缓存...")
                        } else {
                            Icon(Icons.Outlined.Sync, contentDescription = null, modifier = Modifier.size(18.dp))
                            Spacer(modifier = Modifier.width(6.dp))
                            Text("全部立即同步")
                        }
                    }
                }
            }
        }

        if (!state.offlineError.isNullOrBlank()) {
            item {
                Text(
                    state.offlineError,
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.error
                )
            }
        }

        if (state.offlineItems.isEmpty()) {
            item {
                RockPanEmptyView(
                    title = "暂无离线缓存文件",
                    subtitle = "在「文件」页打开任意非加密文件的操作菜单，选择「固定为离线缓存」即可离线查阅。",
                    icon = Icons.Outlined.OfflinePin,
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(vertical = 32.dp)
                )
            }
        } else {
            items(state.offlineItems, key = { it.id }) { item ->
                Card(
                    shape = RoundedCornerShape(16.dp),
                    colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
                ) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(14.dp),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Column(modifier = Modifier.weight(1f)) {
                            Text(
                                text = formatMiddleEllipsis(offlineCacheDisplayName(item.vfsPath), 26),
                                style = MaterialTheme.typography.titleSmall,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis
                            )
                            Text(
                                text = buildString {
                                    append(offlineCacheStatusLabel(item.status))
                                    append(" · ")
                                    append(formatByteSize(item.sizeBytes))
                                    if (item.updatedAt > 0L) {
                                        append(" · ")
                                        append(formatRelativeTime(item.updatedAt))
                                    }
                                },
                                style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }
                        IconButton(
                            onClick = { viewModel.syncOfflineCacheItem(item.id) },
                            enabled = !state.isSyncingOffline
                        ) {
                            Icon(Icons.Outlined.Sync, contentDescription = "同步此项")
                        }
                        IconButton(onClick = { viewModel.deleteOfflineCacheItem(item.id) }) {
                            Icon(
                                Icons.Outlined.DeleteOutline,
                                contentDescription = "移除缓存",
                                tint = MaterialTheme.colorScheme.error
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun RomKeepAliveSubScreen(
    state: ProfileUiState,
    batteryIgnored: Boolean,
    notifAllowed: Boolean,
    viewModel: ProfileViewModel,
    onBack: () -> Unit,
    onShowHint: (String) -> Unit,
    showBackButton: Boolean = true,
    modifier: Modifier = Modifier
) {
    val context = LocalContext.current
    val activeGuide = state.allRomGuides.firstOrNull { it.vendorKey == state.selectedRomKey }
        ?: state.matchedRomGuide

    LazyColumn(
        modifier = modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        item {
            Row(verticalAlignment = Alignment.CenterVertically) {
                if (showBackButton) {
                    IconButton(onClick = onBack) {
                        Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "返回")
                    }
                }
                Text("ROM 后台保活引导", style = MaterialTheme.typography.titleLarge)
            }
        }

        item {
            Card(
                shape = RoundedCornerShape(18.dp),
                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
            ) {
                Column(
                    modifier = Modifier.padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp)
                ) {
                    Text("实时系统权限状态", style = MaterialTheme.typography.titleSmall)
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween
                    ) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Icon(
                                imageVector = if (batteryIgnored) Icons.Outlined.CheckCircle else Icons.Outlined.WarningAmber,
                                contentDescription = null,
                                tint = if (batteryIgnored) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.tertiary,
                                modifier = Modifier.size(20.dp)
                            )
                            Spacer(modifier = Modifier.width(8.dp))
                            Text("忽略电池优化白名单", style = MaterialTheme.typography.bodyMedium)
                        }
                        Text(
                            text = if (batteryIgnored) "已开启" else "未开启",
                            style = MaterialTheme.typography.labelLarge,
                            color = if (batteryIgnored) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.tertiary
                        )
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween
                    ) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Icon(
                                imageVector = if (notifAllowed) Icons.Outlined.NotificationsActive else Icons.Outlined.WarningAmber,
                                contentDescription = null,
                                tint = if (notifAllowed) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.tertiary,
                                modifier = Modifier.size(20.dp)
                            )
                            Spacer(modifier = Modifier.width(8.dp))
                            Text("前台常驻通知权限", style = MaterialTheme.typography.bodyMedium)
                        }
                        Text(
                            text = if (notifAllowed) "已允许" else "未允许",
                            style = MaterialTheme.typography.labelLarge,
                            color = if (notifAllowed) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.tertiary
                        )
                    }

                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp)
                    ) {
                        Button(
                            onClick = {
                                if (!AndroidKeepAliveHelper.openIgnoreBatteryOptimizationSettings(context)) {
                                    onShowHint("无法打开系统电池设置页")
                                }
                            },
                            modifier = Modifier.weight(1f)
                        ) {
                            Text("申请电池白名单")
                        }
                        OutlinedButton(
                            onClick = {
                                if (!AndroidKeepAliveHelper.openVendorAutoStartSettings(context, activeGuide?.vendorComponent)) {
                                    onShowHint("未找到厂商自启动页，已尝试打开应用信息")
                                }
                            },
                            modifier = Modifier.weight(1f)
                        ) {
                            Icon(Icons.AutoMirrored.Outlined.OpenInNew, contentDescription = null, modifier = Modifier.size(16.dp))
                            Spacer(modifier = Modifier.width(4.dp))
                            Text("自启动设置")
                        }
                    }
                    TextButton(
                        onClick = { AndroidKeepAliveHelper.openAppDetailsSettings(context) },
                        modifier = Modifier.align(Alignment.End)
                    ) {
                        Text("打开应用信息页")
                    }
                }
            }
        }

        if (state.allRomGuides.isNotEmpty()) {
            item {
                LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    items(state.allRomGuides, key = { it.vendorKey }) { guide ->
                        val shortLabel = guide.displayName.substringBefore("（").substringBefore("/")
                        FilterChip(
                            selected = guide.vendorKey == activeGuide?.vendorKey,
                            onClick = { viewModel.selectRomGuide(guide.vendorKey) },
                            label = { Text(shortLabel.trim()) }
                        )
                    }
                }
            }
        }

        if (activeGuide != null) {
            item {
                Card(
                    shape = RoundedCornerShape(18.dp),
                    colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
                ) {
                    Column(
                        modifier = Modifier.padding(16.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp)
                    ) {
                        Text(activeGuide.displayName, style = MaterialTheme.typography.titleMedium)
                        Text(
                            activeGuide.summary,
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                        HorizontalDivider()
                        activeGuide.steps.forEachIndexed { idx, step ->
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.Top
                            ) {
                                Surface(
                                    shape = RoundedCornerShape(999.dp),
                                    color = MaterialTheme.colorScheme.primaryContainer,
                                    modifier = Modifier.size(22.dp)
                                ) {
                                    Box(contentAlignment = Alignment.Center) {
                                        Text(
                                            text = "${idx + 1}",
                                            style = MaterialTheme.typography.labelSmall.copy(fontWeight = FontWeight.Bold),
                                            color = MaterialTheme.colorScheme.onPrimaryContainer
                                        )
                                    }
                                }
                                Spacer(modifier = Modifier.width(10.dp))
                                Text(
                                    text = step,
                                    style = MaterialTheme.typography.bodyMedium,
                                    modifier = Modifier.weight(1f)
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun MasterPasswordSheet(
    hasMasterPassword: Boolean,
    isSaving: Boolean,
    errorMessage: String?,
    onDismiss: () -> Unit,
    onSubmit: (action: String, currentPwd: String, newPwd: String, confirmPwd: String) -> Unit,
    onVerifyPasswordForBiometric: (currentPwd: String, onVerified: () -> Unit, onError: (String) -> Unit) -> Unit,
    onShowHint: (String) -> Unit,
    onLockVault: () -> Unit
) {
    val context = LocalContext.current
    val semantic = MaterialTheme.semanticColors
    var action by remember(hasMasterPassword) {
        mutableStateOf(if (hasMasterPassword) "change" else "enable")
    }
    var currentPwd by remember { mutableStateOf("") }
    var newPwd by remember { mutableStateOf("") }
    var confirmPwd by remember { mutableStateOf("") }
    var pwdVisible by remember { mutableStateOf(false) }

    val biometricAvailable = remember(context) { BiometricVaultHelper.isBiometricAvailable(context) }
    var biometricEnabled by remember(context, hasMasterPassword) {
        mutableStateOf(hasMasterPassword && BiometricVaultHelper.isEnabled(context))
    }
    var showBiometricEnrollDialog by remember { mutableStateOf(false) }
    var bioVerifyPwd by remember { mutableStateOf("") }
    var bioVerifyError by remember { mutableStateOf<String?>(null) }
    var bioVerifying by remember { mutableStateOf(false) }

    ModalBottomSheet(onDismissRequest = onDismiss) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 20.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween
            ) {
                Text("保险箱与安全解锁", style = MaterialTheme.typography.titleLarge)
                InfoHelpButton(
                    title = "保险箱加密原理",
                    summary = "开启主密码后，重启应用或手动锁定时须验证主密码解封本机网盘凭据。",
                    bullets = listOf(
                        "主密码通过 Argon2id 与 AES-256-GCM 保护本机密钥，修改主密码 O(1) 重封装。",
                        "生物识别解锁使用 AndroidKeyStore 硬件绑定密钥封存密文于私有免备份目录，绝不明文保存主密码。"
                    )
                )
            }

            if (hasMasterPassword) {
                // 指纹 / 面容解锁开关
                RockPanSurfaceCard(shape = MaterialTheme.shapes.medium) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 14.dp, vertical = 12.dp),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        SemanticIconBadge(
                            icon = Icons.Outlined.Fingerprint,
                            tint = semantic.code,
                            containerColor = semantic.codeContainer
                        )
                        Spacer(modifier = Modifier.width(12.dp))
                        Column(modifier = Modifier.weight(1f)) {
                            Text("指纹 / 面容解锁", style = MaterialTheme.typography.titleSmall)
                            Text(
                                text = when {
                                    !biometricAvailable -> "当前设备未录入或不支持强生物识别"
                                    biometricEnabled -> "已开启硬件密钥绑定保护"
                                    else -> "验证主密码后即可一键解锁"
                                },
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }
                        Switch(
                            checked = biometricEnabled,
                            enabled = biometricAvailable && !isSaving && !bioVerifying,
                            onCheckedChange = { wantEnable ->
                                if (!wantEnable) {
                                    BiometricVaultHelper.clear(context)
                                    biometricEnabled = false
                                    onShowHint("已关闭生物识别解锁并清除硬件密钥")
                                } else {
                                    bioVerifyPwd = ""
                                    bioVerifyError = null
                                    showBiometricEnrollDialog = true
                                }
                            }
                        )
                    }
                }

                val options = listOf("change" to "修改主密码", "disable" to "关闭保护")
                SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                    options.forEachIndexed { idx, (key, label) ->
                        SegmentedButton(
                            shape = SegmentedButtonDefaults.itemShape(idx, options.size),
                            selected = action == key,
                            onClick = { action = key }
                        ) {
                            Text(label)
                        }
                    }
                }
            } else {
                Text(
                    "设置至少 8 位主密码后，即可保护本机网盘凭据并启用指纹 / 面容解锁。",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }

            if (action == "change" || action == "disable") {
                OutlinedTextField(
                    value = currentPwd,
                    onValueChange = { currentPwd = it },
                    label = { Text("当前主密码") },
                    singleLine = true,
                    visualTransformation = if (pwdVisible) VisualTransformation.None else PasswordVisualTransformation(),
                    trailingIcon = {
                        IconButton(onClick = { pwdVisible = !pwdVisible }) {
                            Icon(
                                if (pwdVisible) Icons.Outlined.VisibilityOff else Icons.Outlined.Visibility,
                                contentDescription = "切换密码可见"
                            )
                        }
                    },
                    modifier = Modifier.fillMaxWidth()
                )
            }

            if (action == "enable" || action == "change") {
                OutlinedTextField(
                    value = newPwd,
                    onValueChange = { newPwd = it },
                    label = { Text("新主密码（至少 8 位）") },
                    singleLine = true,
                    visualTransformation = if (pwdVisible) VisualTransformation.None else PasswordVisualTransformation(),
                    modifier = Modifier.fillMaxWidth()
                )
                OutlinedTextField(
                    value = confirmPwd,
                    onValueChange = { confirmPwd = it },
                    label = { Text("确认新主密码") },
                    singleLine = true,
                    visualTransformation = if (pwdVisible) VisualTransformation.None else PasswordVisualTransformation(),
                    modifier = Modifier.fillMaxWidth()
                )
            }

            if (!errorMessage.isNullOrBlank()) {
                Text(errorMessage, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
            }

            Button(
                onClick = { onSubmit(action, currentPwd, newPwd, confirmPwd) },
                enabled = !isSaving,
                shape = MaterialTheme.shapes.small,
                modifier = Modifier.fillMaxWidth()
            ) {
                if (isSaving) {
                    CircularProgressIndicator(
                        color = MaterialTheme.colorScheme.onPrimary,
                        strokeWidth = 2.dp,
                        modifier = Modifier.size(18.dp)
                    )
                    Spacer(modifier = Modifier.width(8.dp))
                }
                Text(
                    when (action) {
                        "enable" -> "开启主密码保护"
                        "change" -> "保存新主密码"
                        else -> "关闭主密码保护"
                    }
                )
            }

            if (hasMasterPassword) {
                OutlinedButton(
                    onClick = onLockVault,
                    shape = MaterialTheme.shapes.small,
                    modifier = Modifier.fillMaxWidth()
                ) {
                    Icon(Icons.Outlined.Lock, contentDescription = null, modifier = Modifier.size(18.dp))
                    Spacer(modifier = Modifier.width(6.dp))
                    Text("立即锁定保险箱")
                }
            }
        }
    }

    if (showBiometricEnrollDialog) {
        AlertDialog(
            onDismissRequest = {
                if (!bioVerifying) {
                    bioVerifyPwd = ""
                    showBiometricEnrollDialog = false
                }
            },
            title = { Text("验证主密码以开启生物识别") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(
                        "请先输入当前主密码，验证通过后将通过系统指纹 / 面容硬件加密封存。",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                    OutlinedTextField(
                        value = bioVerifyPwd,
                        onValueChange = { bioVerifyPwd = it; bioVerifyError = null },
                        label = { Text("当前主密码") },
                        singleLine = true,
                        enabled = !bioVerifying,
                        isError = !bioVerifyError.isNullOrBlank(),
                        visualTransformation = PasswordVisualTransformation(),
                        modifier = Modifier.fillMaxWidth()
                    )
                    if (!bioVerifyError.isNullOrBlank()) {
                        Text(
                            text = bioVerifyError.orEmpty(),
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.error
                        )
                    }
                }
            },
            confirmButton = {
                Button(
                    enabled = !bioVerifying && bioVerifyPwd.isNotEmpty(),
                    onClick = {
                        val activity = context.findFragmentActivity()
                        if (activity == null) {
                            bioVerifyError = "当前页面无法发起生物识别认证"
                            return@Button
                        }
                        val pwdCopy = bioVerifyPwd
                        bioVerifying = true
                        bioVerifyError = null
                        onVerifyPasswordForBiometric(
                            pwdCopy,
                            {
                                val pwdBytes = pwdCopy.toByteArray(Charsets.UTF_8)
                                bioVerifyPwd = ""
                                BiometricVaultHelper.enroll(
                                    activity = activity,
                                    masterPasswordBytes = pwdBytes,
                                    onSuccess = {
                                        bioVerifying = false
                                        biometricEnabled = true
                                        showBiometricEnrollDialog = false
                                        onShowHint("已开启指纹 / 面容解锁")
                                    },
                                    onError = { errMsg ->
                                        bioVerifying = false
                                        bioVerifyError = errMsg
                                    }
                                )
                            },
                            { errMsg ->
                                bioVerifying = false
                                bioVerifyError = errMsg
                            }
                        )
                    }
                ) {
                    Text(if (bioVerifying) "验证中..." else "验证并启用")
                }
            },
            dismissButton = {
                TextButton(
                    enabled = !bioVerifying,
                    onClick = {
                        bioVerifyPwd = ""
                        showBiometricEnrollDialog = false
                    }
                ) {
                    Text("取消")
                }
            }
        )
    }
}
