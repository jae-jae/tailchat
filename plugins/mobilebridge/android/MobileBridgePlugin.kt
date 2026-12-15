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
import android.os.SystemClock
import android.provider.MediaStore
import android.provider.OpenableColumns
import android.provider.Settings
import android.webkit.MimeTypeMap
import android.view.InputDevice
import android.view.KeyCharacterMap
import android.view.KeyEvent
import android.view.View
import android.view.ViewTreeObserver
import android.view.Window
import androidx.activity.OnBackPressedCallback
import androidx.core.content.FileProvider
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
import java.text.SimpleDateFormat
import java.util.Collections
import java.util.Date
import java.util.Locale
import java.util.UUID
import java.util.WeakHashMap

/**
 * MyGo native plugin bridging Android TransferForegroundService and ShareReceiverActivity
 * to TailChat's Go mobilebridge controller.
 */
class MobileBridgePlugin : MyGoPlugin {

    private val layoutWatchedActivities =
        Collections.newSetFromMap(WeakHashMap<MyGoActivity, Boolean>())
    private val backHookedActivities =
        Collections.newSetFromMap(WeakHashMap<MyGoActivity, Boolean>())

    init {
        registerTvSupport()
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

            "takePhoto" -> {
                launchCameraCapture(ctx, reply)
            }

            "pickPhotoLibrary" -> {
                launchPhotoLibraryPicker(ctx, reply)
            }

            "isTV" -> {
                val tv = isTvDevice(ctx)
                if (tv) {
                    installTvSupport(PluginHost.activity, registerBackCallback = true)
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

    private fun registerTvSupport() {
        val appCtx = PluginHost.context.applicationContext
        if (!isTvDevice(appCtx)) {
            return
        }
        val app = appCtx as? Application
        app?.registerActivityLifecycleCallbacks(
            object : Application.ActivityLifecycleCallbacks {
                override fun onActivityCreated(activity: Activity, savedInstanceState: Bundle?) {
                    // Add OnBackPressedCallback after onCreate completes so it stays ahead of HostImpl.backCallback.
                    installTvSupport(activity, registerBackCallback = false)
                }

                override fun onActivityStarted(activity: Activity) {
                    installTvSupport(activity, registerBackCallback = true)
                }

                override fun onActivityResumed(activity: Activity) {
                    installTvSupport(activity, registerBackCallback = true)
                }

                override fun onActivityPaused(activity: Activity) {}

                override fun onActivityStopped(activity: Activity) {}

                override fun onActivitySaveInstanceState(activity: Activity, outState: Bundle) {}

                override fun onActivityDestroyed(activity: Activity) {}
            },
        )
        // registerPlugins() runs at the end of MyGoActivity.onCreate (after HostImpl.backCallback is added).
        installTvSupport(PluginHost.activity, registerBackCallback = true)
    }

    private fun installTvSupport(activity: Activity?, registerBackCallback: Boolean) {
        val target = activity as? MyGoActivity ?: return
        if (!isTvDevice(target)) return
        val window = target.window ?: return
        val current = window.callback
        if (current != null && current !is TvKeyRemapWindowCallback) {
            window.callback = TvKeyRemapWindowCallback(target, current)
        }
        if (registerBackCallback) {
            ensureTvBackCallback(target)
        }
        ensureContentFocus(window)
        window.decorView.post { ensureContentFocus(target.window) }
        if (layoutWatchedActivities.add(target)) {
            val vto = window.decorView.viewTreeObserver
            vto.addOnGlobalLayoutListener(
                ViewTreeObserver.OnGlobalLayoutListener {
                    if (target.isFinishing || target.isDestroyed) return@OnGlobalLayoutListener
                    val w = target.window ?: return@OnGlobalLayoutListener
                    if (w.currentFocus == null && target.hasWindowFocus()) {
                        ensureContentFocus(w)
                    }
                },
            )
        }
    }

    private fun ensureTvBackCallback(activity: MyGoActivity) {
        if (!backHookedActivities.add(activity)) return
        activity.onBackPressedDispatcher.addCallback(
            activity,
            object : OnBackPressedCallback(true) {
                override fun handleOnBackPressed() {
                    val win = activity.window
                    ensureContentFocus(win)
                    val downTime = SystemClock.uptimeMillis()
                    val escDown = KeyEvent(
                        downTime,
                        downTime,
                        KeyEvent.ACTION_DOWN,
                        KeyEvent.KEYCODE_ESCAPE,
                        0,
                        0,
                        KeyCharacterMap.VIRTUAL_KEYBOARD,
                        0,
                        0,
                        InputDevice.SOURCE_KEYBOARD,
                    )
                    val handled = win?.callback?.dispatchKeyEvent(escDown) == true
                    if (handled) {
                        val escUp = KeyEvent(
                            downTime,
                            SystemClock.uptimeMillis(),
                            KeyEvent.ACTION_UP,
                            KeyEvent.KEYCODE_ESCAPE,
                            0,
                            0,
                            KeyCharacterMap.VIRTUAL_KEYBOARD,
                            0,
                            0,
                            InputDevice.SOURCE_KEYBOARD,
                        )
                        win?.callback?.dispatchKeyEvent(escUp)
                        return
                    }
                    if (!HostImpl.back()) {
                        activity.moveTaskToBack(true)
                    }
                }
            },
        )
    }

    private fun ensureContentFocus(window: Window?) {
        window ?: return
        if (window.currentFocus != null) return
        val frontView = HostImpl.front()?.view
        if (frontView != null && frontView.isAttachedToWindow && frontView.requestFocus(View.FOCUS_DOWN)) {
            return
        }
        window.decorView.requestFocus(View.FOCUS_DOWN)
    }

    private inner class TvKeyRemapWindowCallback(
        private val activity: MyGoActivity,
        private val delegate: Window.Callback,
    ) : Window.Callback by delegate {
        private var backHandledDown = false

        override fun onWindowFocusChanged(hasFocus: Boolean) {
            delegate.onWindowFocusChanged(hasFocus)
            if (hasFocus) {
                ensureContentFocus(activity.window)
                activity.window?.decorView?.post { ensureContentFocus(activity.window) }
            }
        }

        override fun dispatchKeyEvent(event: KeyEvent): Boolean {
            val win = activity.window
            if (win?.currentFocus == null) {
                ensureContentFocus(win)
            }
            if (event.keyCode == KeyEvent.KEYCODE_BACK) {
                return handleBackKeyEvent(event)
            }
            return delegate.dispatchKeyEvent(remapTvKeyEvent(event))
        }

        private fun handleBackKeyEvent(event: KeyEvent): Boolean {
            return when (event.action) {
                KeyEvent.ACTION_DOWN -> {
                    if (event.repeatCount > 0) {
                        if (backHandledDown) {
                            delegate.dispatchKeyEvent(remapKeyCode(event, KeyEvent.KEYCODE_ESCAPE))
                            true
                        } else {
                            delegate.dispatchKeyEvent(event)
                        }
                    } else {
                        val handled = delegate.dispatchKeyEvent(remapKeyCode(event, KeyEvent.KEYCODE_ESCAPE))
                        backHandledDown = handled
                        if (handled) {
                            true
                        } else {
                            delegate.dispatchKeyEvent(event)
                        }
                    }
                }
                KeyEvent.ACTION_UP -> {
                    if (backHandledDown) {
                        backHandledDown = false
                        delegate.dispatchKeyEvent(remapKeyCode(event, KeyEvent.KEYCODE_ESCAPE))
                        true
                    } else {
                        delegate.dispatchKeyEvent(event)
                    }
                }
                else -> delegate.dispatchKeyEvent(event)
            }
        }

        private fun remapTvKeyEvent(event: KeyEvent): KeyEvent {
            return when (event.keyCode) {
                KeyEvent.KEYCODE_DPAD_CENTER,
                KeyEvent.KEYCODE_BUTTON_A,
                KeyEvent.KEYCODE_NUMPAD_ENTER -> remapKeyCode(event, KeyEvent.KEYCODE_ENTER)
                else -> event
            }
        }

        private fun remapKeyCode(event: KeyEvent, keyCode: Int): KeyEvent {
            return KeyEvent(
                event.downTime,
                event.eventTime,
                event.action,
                keyCode,
                event.repeatCount,
                event.metaState,
                event.deviceId,
                event.scanCode,
                event.flags,
                event.source,
            )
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

    private fun launchCameraCapture(ctx: android.content.Context, reply: PluginReply) {
        if (!ctx.packageManager.hasSystemFeature(PackageManager.FEATURE_CAMERA_ANY)) {
            reply.failure(PluginFailure("Unavailable", "Camera unavailable on this device"))
            return
        }
        val act = PluginHost.activity
        if (act == null) {
            reply.failure(PluginFailure("Unavailable", "No active Activity for camera capture"))
            return
        }
        PluginHost.requestPermissions(arrayOf(Manifest.permission.CAMERA)) { granted ->
            if (!granted) {
                reply.failure(PluginFailure("PermissionDenied", "Camera permission denied"))
                return@requestPermissions
            }
            runCatching {
                val captureDir = File(ctx.cacheDir, "tailchat-capture").apply { mkdirs() }
                val ts = SimpleDateFormat("yyyyMMdd-HHmmss", Locale.US).format(Date())
                val outFile = File(captureDir, "photo-$ts-${UUID.randomUUID().toString().take(6)}.jpg")
                val contentUri = FileProvider.getUriForFile(
                    ctx,
                    "${ctx.packageName}.mygo.files",
                    outFile,
                )
                val intent = Intent(MediaStore.ACTION_IMAGE_CAPTURE).apply {
                    putExtra(MediaStore.EXTRA_OUTPUT, contentUri)
                    addFlags(Intent.FLAG_GRANT_WRITE_URI_PERMISSION or Intent.FLAG_GRANT_READ_URI_PERMISSION)
                }
                PluginHost.startForResult(intent) { resultCode, _ ->
                    if (resultCode == Activity.RESULT_OK && outFile.isFile && outFile.length() > 0L) {
                        reply.success(
                            JSONObject().apply {
                                put("paths", JSONArray(listOf(outFile.absolutePath)))
                                put("cancelled", false)
                            },
                        )
                    } else {
                        runCatching { outFile.delete() }
                        reply.success(
                            JSONObject().apply {
                                put("paths", JSONArray())
                                put("cancelled", true)
                            },
                        )
                    }
                }
            }.onFailure { err ->
                reply.failure(PluginFailure("CameraError", err.message ?: err.toString()))
            }
        }
    }

    private fun launchPhotoLibraryPicker(ctx: android.content.Context, reply: PluginReply) {
        if (PluginHost.activity == null) {
            reply.failure(PluginFailure("Unavailable", "No active Activity for photo library picker"))
            return
        }
        runCatching {
            val intent = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
                Intent(MediaStore.ACTION_PICK_IMAGES).apply {
                    putExtra(MediaStore.EXTRA_PICK_IMAGES_MAX, MediaStore.getPickImagesMaxLimit())
                }
            } else {
                Intent(Intent.ACTION_GET_CONTENT).apply {
                    type = "*/*"
                    putExtra(Intent.EXTRA_MIME_TYPES, arrayOf("image/*", "video/*"))
                    putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true)
                    addCategory(Intent.CATEGORY_OPENABLE)
                }
            }
            PluginHost.startForResult(intent) { resultCode, data ->
                if (resultCode != Activity.RESULT_OK || data == null) {
                    reply.success(
                        JSONObject().apply {
                            put("paths", JSONArray())
                            put("cancelled", true)
                        },
                    )
                    return@startForResult
                }
                val uris = ArrayList<Uri>()
                val clip = data.clipData
                if (clip != null) {
                    for (i in 0 until clip.itemCount) {
                        clip.getItemAt(i)?.uri?.let { uris.add(it) }
                    }
                } else {
                    data.data?.let { uris.add(it) }
                }
                if (uris.isEmpty()) {
                    reply.success(
                        JSONObject().apply {
                            put("paths", JSONArray())
                            put("cancelled", true)
                        },
                    )
                    return@startForResult
                }
                Thread {
                    val copied = ArrayList<String>(uris.size)
                    val batchDir = File(ctx.cacheDir, "tailchat-picker/${UUID.randomUUID()}").apply { mkdirs() }
                    uris.forEachIndexed { idx, uri ->
                        copyMediaUriToFile(ctx, uri, batchDir, idx)?.let { copied.add(it) }
                    }
                    if (copied.isEmpty()) {
                        reply.failure(PluginFailure("PickerError", "Failed to read selected media"))
                    } else {
                        reply.success(
                            JSONObject().apply {
                                put("paths", JSONArray(copied))
                                put("cancelled", false)
                            },
                        )
                    }
                }.start()
            }
        }.onFailure { err ->
            reply.failure(PluginFailure("PickerError", err.message ?: err.toString()))
        }
    }

    private fun copyMediaUriToFile(
        ctx: android.content.Context,
        uri: Uri,
        batchDir: File,
        index: Int,
    ): String? {
        val resolver = ctx.contentResolver
        var displayName: String? = null
        runCatching {
            resolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { cursor ->
                if (cursor.moveToFirst()) {
                    val col = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                    if (col >= 0) displayName = cursor.getString(col)
                }
            }
        }
        var safeName = (displayName ?: "").substringAfterLast('/').substringAfterLast('\\').trim()
        if (safeName.isEmpty() || safeName == "." || safeName == "..") {
            val mime = resolver.getType(uri)
            val ext = MimeTypeMap.getSingleton().getExtensionFromMimeType(mime) ?: "bin"
            safeName = "media-${index + 1}.$ext"
        }
        val itemDir = File(batchDir, "$index").apply { mkdirs() }
        val target = File(itemDir, safeName)
        return runCatching {
            resolver.openInputStream(uri)?.use { input ->
                FileOutputStream(target).use { output ->
                    input.copyTo(output, bufferSize = 64 * 1024)
                }
            } ?: return null
            target.absolutePath
        }.getOrNull()
    }
}
