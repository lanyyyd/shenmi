package com.teatt.pocket.feature.update

import com.teatt.pocket.ui.motion.*
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.teatt.pocket.core.AppVersion

/**
 * 更新弹窗宿主，挂在 RootScreen 上。
 * 自动检查只在有新版本时弹，手动检查则总是给结果。
 */
@Composable
fun UpdateDialogHost(state: UpdateDialogState?, onDismiss: () -> Unit) {
    val context = LocalContext.current

    when (state) {
        is UpdateDialogState.Available -> {
            val info = state.info
            val dl = UpdateCenter.downloadState
            val running = dl is UpdateDownloadState.Running
            AlertDialog(
                modifier = Modifier.arrive(),
                onDismissRequest = onDismiss,
                title = { Text("发现新版本 ${info.version}") },
                text = {
                    Column(Modifier.smoothSize().heightIn(max = 320.dp).verticalScroll(rememberScrollState())) {
                        Text(
                            "当前 ${AppVersion.current} · ${formatSize(info.fileSize)}",
                            fontSize = 12.sp,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                        Text(
                            if (info.notes.isNotBlank()) info.notes.trim() else "修复问题并优化体验",
                            fontSize = 13.sp
                        )
                        if (dl is UpdateDownloadState.Running) {
                            Spacer(Modifier.height(14.dp))
                            if (dl.total > 0) {
                                val fraction = smoothProgress(dl.downloaded.toFloat() / dl.total)
                                LinearProgressIndicator(
                                    progress = { fraction.value },
                                    modifier = Modifier.fillMaxWidth()
                                )
                                Spacer(Modifier.height(6.dp))
                                Text(
                                    "正在下载 ${formatSize(dl.downloaded)} / ${formatSize(dl.total)}",
                                    fontSize = 12.sp,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant
                                )
                            } else {
                                LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
                                Spacer(Modifier.height(6.dp))
                                Text(
                                    "正在下载 ${formatSize(dl.downloaded)}",
                                    fontSize = 12.sp,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant
                                )
                            }
                        }
                        if (dl is UpdateDownloadState.Failed) {
                            Spacer(Modifier.height(10.dp))
                            Text(dl.message, fontSize = 12.sp, color = MaterialTheme.colorScheme.error)
                        }
                    }
                },
                confirmButton = {
                    TextButton(
                        onClick = { UpdateCenter.startDownload(context, info) },
                        enabled = !running
                    ) {
                        Text(
                            when {
                                running -> "下载中…"
                                dl is UpdateDownloadState.Failed -> "重试"
                                else -> "立即更新"
                            }
                        )
                    }
                },
                dismissButton = {
                    TextButton(onClick = onDismiss) { Text(if (running) "后台下载" else "稍后") }
                }
            )
        }

        is UpdateDialogState.Message -> AlertDialog(
            onDismissRequest = onDismiss,
            title = { Text(state.title) },
            text = { Text(state.body) },
            confirmButton = { TextButton(onClick = onDismiss) { Text("好") } }
        )

        null -> Unit
    }
}

private fun formatSize(bytes: Long): String = when {
    bytes <= 0 -> "大小未知"
    bytes < 1024 -> "$bytes B"
    bytes < 1024 * 1024 -> "${bytes / 1024} KB"
    else -> String.format("%.1f MB", bytes / 1024.0 / 1024.0)
}
