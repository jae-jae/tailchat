package dev.mygo

import android.Manifest
import android.app.Activity
import android.app.Application
import android.app.UiModeManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.view.KeyEvent
import android.view.Window
import androidx.core.content.FileProvider
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.util.UUID

/**
 * MyGo native plugin bridging Android TransferForegroundService and ShareReceiverActivity
 * to TailChat's Go mobilebridge controller.
 */
class MobileBridgePlugin : MyGoPlugin {

    init {
        registerTvKeyRemap()
    }

    companion object {
        private const val PLUGIN_ID = "mobilebridge"
        private val lock = Any()
        private val pendingShares = ArrayList<JSONObject>()
        @Volatile
        private var goReady = false

        /**
         * Called by ShareReceiverActivity after copying shared ContentResolver URIs.
         * Emits immediately when Go has drained the initial queue, or buffers until Go boots.
         */
        fun emitShare(text: String?, files: List<String>) {
            val payload = JSONObject().apply {
                put("id", UUID.randomUUID().toString())
                if (!text.isNullOrEmpty()) put("text", text)
                put("files", JSONArray(files))
                put("source", "android_share")
            }
            val shouldEmitNow: Boolean
            synchronized(lock) {
                shouldEmitNow = goReady
                if (!goReady) {
                    pendingShares.add(payload)
                }
            }
            if (shouldEmitNow) {
                PluginHost.emit(PLUGIN_ID, "share", payload)
            }
        }
    }

    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        val ctx = PluginHost.context
        when (method) {
            "startForeground" -> {
                val title = args.optString("title", "TailChat Transfer")
                val detail = args.optString("detail", "Syncing files...")
                val progress = args.optInt("progress_pct", 0)
                runCatching {
                    TransferForegroundService.start(ctx, title, detail, progress)
                }.onSuccess {
                    reply.success(null)
                }.onFailure { err ->
                    reply.failure(PluginFailure("ForegroundError", err.message ?: err.toString()))
                }
            }

            "updateForeground" -> {
                val title = args.optString("title", "TailChat Transfer")
                val detail = args.optString("detail", "Syncing files...")
                val progress = args.optInt("progress_pct", 0)
                runCatching {
                    TransferForegroundService.update(ctx, title, detail, progress)
                }.onSuccess {
                    reply.success(null)
                }.onFailure { err ->
                    reply.failure(PluginFailure("ForegroundError", err.message ?: err.toString()))
                }
            }

            "stopForeground" -> {
                TransferForegroundService.stop(ctx)
                reply.success(null)
            }

            "setActiveTransfers" -> {
                // Handled via TransferForegroundService on Android.
                reply.success(null)
            }

            "drainOutbox" -> {
                val drained = JSONArray()
                synchronized(lock) {
                    goReady = true
                    for (item in pendingShares) {
                        drained.put(item)
                    }
                    pendingShares.clear()
                }
                reply.success(drained)
            }

            "getDeviceModel" -> {
                val model = (Build.MODEL ?: "").trim()
                val manufacturer = (Build.MANUFACTURER ?: "").trim()
                val label = when {
                    model.isEmpty() -> manufacturer
                    manufacturer.isEmpty() -> model
                    model.startsWith(manufacturer, ignoreCase = true) ||
                        model.startsWith("Pixel", ignoreCase = true) -> model
                    else -> "${manufacturer.replaceFirstChar { it.uppercase() }} $model"
                }
                reply.success(label)
            }

            "installAPK" -> {
                val rawPath = args.optString("path", "").trim()
                if (rawPath.isEmpty()) {
                    reply.failure(PluginFailure("InvalidArgument", "missing APK path"))
                    return
                }
                runCatching {
                    val src = File(rawPath)
                    if (!src.isFile || !src.canRead()) {
                        throw IllegalArgumentException("APK file not found: $rawPath")
                    }
                    // Ensure the APK lives inside a directory exposed by MyGo's FileProvider
                    // (cacheDir or filesDir), copying into cacheDir/tailchat-updates if needed.
                    val cacheCanonical = ctx.cacheDir.canonicalPath
                    val filesCanonical = ctx.filesDir.canonicalPath
                    val srcCanonical = src.canonicalPath
                    val apkFile = if (
                        srcCanonical.startsWith(cacheCanonical + File.separator) ||
                        srcCanonical.startsWith(filesCanonical + File.separator)
                    ) {
                        src
                    } else {
                        val updatesDir = File(ctx.cacheDir, "tailchat-updates").apply { mkdirs() }
                        val dst = File(updatesDir, src.name)
                        src.copyTo(dst, overwrite = true)
                        dst
                    }

                    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O &&
                        !ctx.packageManager.canRequestPackageInstalls()
                    ) {
                        val settingsIntent = Intent(
                            Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                            Uri.parse("package:${ctx.packageName}"),
                        ).apply {
                            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                        }
                        ctx.startActivity(settingsIntent)
                        JSONObject().apply {
                            put("needs_permission", true)
                            put("launched", false)
                        }
                    } else {
                        val contentUri = FileProvider.getUriForFile(
                            ctx,
                            "${ctx.packageName}.mygo.files",
                            apkFile,
                        )
                        val installIntent = Intent(Intent.ACTION_VIEW).apply {
                            setDataAndType(contentUri, "application/vnd.android.package-archive")
                            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                            addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                        }
                        ctx.startActivity(installIntent)
                        JSONObject().apply {
                            put("needs_permission", false)
                            put("launched", true)
                        }
                    }
                }.onSuccess { result ->
                    reply.success(result)
                }.onFailure { err ->
                    reply.failure(PluginFailure("InstallError", err.message ?: err.toString()))
                }
            }

            "scanQRCode" -> {
                launchQRScanner(ctx, reply)
            }

            "isTV" -> {
                val tv = isTvDevice(ctx)
                if (tv) {
                    installTvKeyRemap(PluginHost.activity)
                }
                reply.success(JSONObject().apply { put("tv", tv) })
            }

            else -> reply.failure(PluginFailure("UnknownMethod", method))
        }
    }

    private fun isTvDevice(context: Context): Boolean {
        val uiMode = context.getSystemService(Context.UI_MODE_SERVICE) as? UiModeManager
        if (uiMode?.currentModeType == Configuration.UI_MODE_TYPE_TELEVISION) {
            return true
        }
        return context.packageManager.hasSystemFeature(PackageManager.FEATURE_LEANBACK)
    }

    private fun registerTvKeyRemap() {
        val appCtx = PluginHost.context.applicationContext
        if (!isTvDevice(appCtx)) {
            return
        }
        val app = appCtx as? Application
        app?.registerActivityLifecycleCallbacks(
            object : Application.ActivityLifecycleCallbacks {
                override fun onActivityCreated(activity: Activity, savedInstanceState: Bundle?) {
                    installTvKeyRemap(activity)
                }

                override fun onActivityStarted(activity: Activity) {}

                override fun onActivityResumed(activity: Activity) {
                    installTvKeyRemap(activity)
                }

                override fun onActivityPaused(activity: Activity) {}

                override fun onActivityStopped(activity: Activity) {}

                override fun onActivitySaveInstanceState(activity: Activity, outState: Bundle) {}

                override fun onActivityDestroyed(activity: Activity) {}
            },
        )
        installTvKeyRemap(PluginHost.activity)
    }

    private fun installTvKeyRemap(activity: Activity?) {
        val target = activity as? MyGoActivity ?: return
        if (!isTvDevice(target)) return
        val window = target.window ?: return
        val current = window.callback ?: return
        if (current is TvKeyRemapWindowCallback) return
        window.callback = TvKeyRemapWindowCallback(current)
    }

    private class TvKeyRemapWindowCallback(
        private val delegate: Window.Callback,
    ) : Window.Callback by delegate {
        override fun dispatchKeyEvent(event: KeyEvent): Boolean {
            return delegate.dispatchKeyEvent(remapTvKeyEvent(event))
        }

        private fun remapTvKeyEvent(event: KeyEvent): KeyEvent {
            return when (event.keyCode) {
                KeyEvent.KEYCODE_DPAD_CENTER,
                KeyEvent.KEYCODE_BUTTON_A,
                KeyEvent.KEYCODE_NUMPAD_ENTER -> KeyEvent(
                    event.downTime,
                    event.eventTime,
                    event.action,
                    KeyEvent.KEYCODE_ENTER,
                    event.repeatCount,
                    event.metaState,
                    event.deviceId,
                    event.scanCode,
                    event.flags,
                    event.source,
                )
                else -> event
            }
        }
    }

    private fun launchQRScanner(ctx: android.content.Context, reply: PluginReply) {
        if (!ctx.packageManager.hasSystemFeature(PackageManager.FEATURE_CAMERA_ANY)) {
            reply.failure(PluginFailure("Unavailable", "Camera unavailable on this device"))
            return
        }
        val act = PluginHost.activity
        if (act == null) {
            reply.failure(PluginFailure("Unavailable", "No active Activity for QR scanner"))
            return
        }
        PluginHost.requestPermissions(arrayOf(Manifest.permission.CAMERA)) { granted ->
            if (!granted) {
                reply.failure(PluginFailure("PermissionDenied", "Camera permission denied"))
                return@requestPermissions
            }
            val currentAct = PluginHost.activity ?: act
            runCatching {
                val intent = Intent(currentAct, QRScannerActivity::class.java)
                PluginHost.startForResult(intent) { resultCode, data ->
                    when (resultCode) {
                        Activity.RESULT_OK -> {
                            val code = data?.getStringExtra(QRScannerActivity.EXTRA_CODE)?.trim().orEmpty()
                            if (code.isNotEmpty()) {
                                reply.success(
                                    JSONObject().apply {
                                        put("code", code)
                                        put("cancelled", false)
                                    },
                                )
                            } else {
                                reply.success(
                                    JSONObject().apply {
                                        put("code", "")
                                        put("cancelled", true)
                                    },
                                )
                            }
                        }
                        Activity.RESULT_CANCELED -> {
                            reply.success(
                                JSONObject().apply {
                                    put("code", "")
                                    put("cancelled", true)
                                },
                            )
                        }
                        else -> {
                            val errMsg = data?.getStringExtra(QRScannerActivity.EXTRA_ERROR)
                                ?: "Failed to start camera QR scanner"
                            reply.failure(PluginFailure("CameraError", errMsg))
                        }
                    }
                }
            }.onFailure { err ->
                reply.failure(PluginFailure("CameraError", err.message ?: err.toString()))
            }
        }
    }
}
