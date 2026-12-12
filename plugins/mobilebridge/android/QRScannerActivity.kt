package dev.mygo

import android.app.Activity
import android.content.Context
import android.content.Intent
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.PorterDuff
import android.graphics.PorterDuffXfermode
import android.graphics.RectF
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.os.Build
import android.os.Bundle
import android.util.Log
import android.util.Size
import android.util.TypedValue
import android.view.Gravity
import android.view.HapticFeedbackConstants
import android.view.View
import android.view.ViewGroup
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.camera.core.Camera
import androidx.camera.core.CameraSelector
import androidx.camera.core.ImageAnalysis
import androidx.camera.core.ImageProxy
import androidx.camera.core.Preview
import androidx.camera.core.resolutionselector.ResolutionSelector
import androidx.camera.core.resolutionselector.ResolutionStrategy
import androidx.camera.lifecycle.ProcessCameraProvider
import androidx.camera.view.PreviewView
import androidx.core.content.ContextCompat
import androidx.core.view.ViewCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import com.google.zxing.BarcodeFormat
import com.google.zxing.BinaryBitmap
import com.google.zxing.DecodeHintType
import com.google.zxing.PlanarYUVLuminanceSource
import com.google.zxing.ReaderException
import com.google.zxing.common.GlobalHistogramBinarizer
import com.google.zxing.common.HybridBinarizer
import com.google.zxing.multi.qrcode.QRCodeMultiReader
import java.util.EnumMap
import java.util.Locale
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Full-screen native Android QR code scanner Activity backed by CameraX + ZXing Core.
 * Works completely offline without Google Play Services (compatible with all Android ROMs).
 */
class QRScannerActivity : ComponentActivity() {

    companion object {
        const val EXTRA_CODE = "tailchat_qr_code"
        const val EXTRA_ERROR = "tailchat_qr_error"
        const val RESULT_ERROR = Activity.RESULT_FIRST_USER + 1
        private const val TAG = "TailChatQR"
    }

    private lateinit var previewView: PreviewView
    private lateinit var torchButton: TextView
    private var cameraProvider: ProcessCameraProvider? = null
    private var activeCamera: Camera? = null
    private var torchEnabled = false
    private var analyzerExecutor: ExecutorService? = null
    private val delivered = AtomicBoolean(false)

    private val isChinese: Boolean
        get() = Locale.getDefault().language.equals("zh", ignoreCase = true)

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        WindowCompat.setDecorFitsSystemWindows(window, false)
        WindowInsetsControllerCompat(window, window.decorView).apply {
            isAppearanceLightStatusBars = false
            isAppearanceLightNavigationBars = false
        }

        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                finishCancelled()
            }
        })

        setContentView(buildScannerLayout())
        startCamera()
    }

    override fun onDestroy() {
        runCatching { cameraProvider?.unbindAll() }
        analyzerExecutor?.shutdownNow()
        analyzerExecutor = null
        super.onDestroy()
    }

    private fun buildScannerLayout(): View {
        val root = FrameLayout(this).apply {
            setBackgroundColor(Color.BLACK)
            layoutParams = ViewGroup.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT,
            )
        }

        previewView = PreviewView(this).apply {
            implementationMode = PreviewView.ImplementationMode.COMPATIBLE
            scaleType = PreviewView.ScaleType.FILL_CENTER
            layoutParams = FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT,
                FrameLayout.LayoutParams.MATCH_PARENT,
            )
        }
        root.addView(previewView)

        val overlay = ScannerOverlayView(this).apply {
            layoutParams = FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT,
                FrameLayout.LayoutParams.MATCH_PARENT,
            )
        }
        root.addView(overlay)

        // Top floating bar: Close button, Title, Torch toggle.
        val topBar = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(dp(16), dp(16), dp(16), dp(12))
            layoutParams = FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT,
                FrameLayout.LayoutParams.WRAP_CONTENT,
                Gravity.TOP,
            )
        }

        val closeBtn = makeCircleIconButton("\u2715") {
            finishCancelled()
        }
        topBar.addView(closeBtn)

        val titleView = TextView(this).apply {
            text = if (isChinese) "扫码配对" else "Scan QR Code"
            setTextColor(Color.WHITE)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 17f)
            typeface = Typeface.create(Typeface.DEFAULT, Typeface.BOLD)
            gravity = Gravity.CENTER
            layoutParams = LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f)
        }
        topBar.addView(titleView)

        torchButton = makeCircleIconButton("\u26A1") {
            toggleTorch()
        }.apply {
            visibility = View.INVISIBLE
        }
        topBar.addView(torchButton)
        root.addView(topBar)

        // Bottom hint pill.
        val hintView = TextView(this).apply {
            text = if (isChinese) {
                "将 TailChat 配对二维码对准取景框"
            } else {
                "Point camera at a TailChat pairing QR code"
            }
            setTextColor(Color.WHITE)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 13.5f)
            gravity = Gravity.CENTER
            setPadding(dp(18), dp(10), dp(18), dp(10))
            background = GradientDrawable().apply {
                setColor(Color.argb(150, 0, 0, 0))
                cornerRadius = dp(999).toFloat()
            }
            layoutParams = FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.WRAP_CONTENT,
                FrameLayout.LayoutParams.WRAP_CONTENT,
                Gravity.BOTTOM or Gravity.CENTER_HORIZONTAL,
            ).apply {
                bottomMargin = dp(56)
                leftMargin = dp(24)
                rightMargin = dp(24)
            }
        }
        root.addView(hintView)

        ViewCompat.setOnApplyWindowInsetsListener(root) { _, insets ->
            val bars = insets.getInsets(WindowInsetsCompat.Type.systemBars())
            topBar.setPadding(dp(16) + bars.left, dp(12) + bars.top, dp(16) + bars.right, dp(12))
            val lp = hintView.layoutParams as FrameLayout.LayoutParams
            lp.bottomMargin = dp(44) + bars.bottom
            hintView.layoutParams = lp
            insets
        }

        return root
    }

    private fun makeCircleIconButton(label: String, onClick: () -> Unit): TextView {
        val size = dp(42)
        return TextView(this).apply {
            text = label
            setTextColor(Color.WHITE)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 18f)
            gravity = Gravity.CENTER
            background = GradientDrawable().apply {
                shape = GradientDrawable.OVAL
                setColor(Color.argb(145, 0, 0, 0))
            }
            layoutParams = LinearLayout.LayoutParams(size, size)
            setOnClickListener { onClick() }
        }
    }

    private fun toggleTorch() {
        val cam = activeCamera ?: return
        if (!cam.cameraInfo.hasFlashUnit()) return
        torchEnabled = !torchEnabled
        cam.cameraControl.enableTorch(torchEnabled)
        torchButton.background = GradientDrawable().apply {
            shape = GradientDrawable.OVAL
            setColor(if (torchEnabled) Color.argb(230, 10, 132, 255) else Color.argb(145, 0, 0, 0))
        }
    }

    private fun startCamera() {
        val future = ProcessCameraProvider.getInstance(this)
        future.addListener({
            if (isFinishing || isDestroyed) return@addListener
            try {
                val provider = future.get()
                cameraProvider = provider

                val preview = Preview.Builder().build().also {
                    it.surfaceProvider = previewView.surfaceProvider
                }

                val executor = Executors.newSingleThreadExecutor()
                analyzerExecutor = executor

                val reader = QRCodeMultiReader()
                val hints = EnumMap<DecodeHintType, Any>(DecodeHintType::class.java).apply {
                    put(DecodeHintType.POSSIBLE_FORMATS, listOf(BarcodeFormat.QR_CODE))
                    put(DecodeHintType.TRY_HARDER, java.lang.Boolean.TRUE)
                    put(DecodeHintType.CHARACTER_SET, "UTF-8")
                }

                val resolutionSelector = ResolutionSelector.Builder()
                    .setResolutionStrategy(
                        ResolutionStrategy(
                            Size(1280, 720),
                            ResolutionStrategy.FALLBACK_RULE_CLOSEST_HIGHER_THEN_LOWER,
                        ),
                    )
                    .build()

                val analysis = ImageAnalysis.Builder()
                    .setResolutionSelector(resolutionSelector)
                    .setBackpressureStrategy(ImageAnalysis.STRATEGY_KEEP_ONLY_LATEST)
                    .build()
                analysis.setAnalyzer(executor) { image ->
                    decodeFrame(image, reader, hints)
                }

                val selector = when {
                    provider.hasCamera(CameraSelector.DEFAULT_BACK_CAMERA) -> CameraSelector.DEFAULT_BACK_CAMERA
                    provider.hasCamera(CameraSelector.DEFAULT_FRONT_CAMERA) -> CameraSelector.DEFAULT_FRONT_CAMERA
                    else -> {
                        finishError("No camera available on this device")
                        return@addListener
                    }
                }

                provider.unbindAll()
                val cam = provider.bindToLifecycle(this, selector, preview, analysis)
                activeCamera = cam
                if (cam.cameraInfo.hasFlashUnit()) {
                    torchButton.visibility = View.VISIBLE
                }
            } catch (e: Exception) {
                Log.e(TAG, "Failed to start camera", e)
                finishError(e.message ?: e.toString())
            }
        }, ContextCompat.getMainExecutor(this))
    }

    private fun decodeFrame(
        image: ImageProxy,
        reader: QRCodeMultiReader,
        hints: Map<DecodeHintType, Any>,
    ) {
        try {
            if (delivered.get()) return
            val w = image.width
            val h = image.height
            if (w <= 0 || h <= 0 || image.planes.isEmpty()) return

            val yPlane = image.planes[0]
            val luma = extractLumaPlane(yPlane, w, h)
            val source = PlanarYUVLuminanceSource(luma, w, h, 0, 0, w, h, false)

            val decoded = decodeWithBinarizers(reader, source, hints)
            if (!decoded.isNullOrBlank() && delivered.compareAndSet(false, true)) {
                runOnUiThread {
                    val feedback = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                        HapticFeedbackConstants.CONFIRM
                    } else {
                        HapticFeedbackConstants.VIRTUAL_KEY
                    }
                    previewView.performHapticFeedback(feedback)
                    setResult(Activity.RESULT_OK, Intent().putExtra(EXTRA_CODE, decoded.trim()))
                    finish()
                }
            }
        } catch (e: Exception) {
            Log.w(TAG, "Frame decode warning: ${e.message}")
        } finally {
            image.close()
        }
    }

    private fun extractLumaPlane(plane: ImageProxy.PlaneProxy, width: Int, height: Int): ByteArray {
        val out = ByteArray(width * height)
        val buf = plane.buffer
        val rowStride = plane.rowStride
        val pixelStride = plane.pixelStride
        val remaining = buf.remaining()

        if (pixelStride == 1 && rowStride == width && remaining >= out.size) {
            buf.get(out, 0, out.size)
            return out
        }

        val raw = ByteArray(remaining)
        buf.get(raw)
        var dstOffset = 0
        for (row in 0 until height) {
            val rowStart = row * rowStride
            if (rowStart >= raw.size) break
            if (pixelStride == 1) {
                val copyLen = minOf(width, raw.size - rowStart)
                System.arraycopy(raw, rowStart, out, dstOffset, copyLen)
            } else {
                for (col in 0 until width) {
                    val srcIdx = rowStart + col * pixelStride
                    if (srcIdx >= raw.size) break
                    out[dstOffset + col] = raw[srcIdx]
                }
            }
            dstOffset += width
        }
        return out
    }

    private fun decodeWithBinarizers(
        reader: QRCodeMultiReader,
        source: PlanarYUVLuminanceSource,
        hints: Map<DecodeHintType, Any>,
    ): String? {
        val primary = tryDecode(reader, BinaryBitmap(HybridBinarizer(source)), hints)
        if (primary != null) return primary
        return tryDecode(reader, BinaryBitmap(GlobalHistogramBinarizer(source)), hints)
    }

    private fun tryDecode(
        reader: QRCodeMultiReader,
        bitmap: BinaryBitmap,
        hints: Map<DecodeHintType, Any>,
    ): String? {
        return try {
            val results = reader.decodeMultiple(bitmap, hints)
            // Prefer TailChat pairing URIs if multiple QR codes are in frame.
            results.firstOrNull { it.text?.trim()?.startsWith("tailchat-pair://") == true }?.text
                ?: results.firstOrNull { !it.text.isNullOrBlank() }?.text
        } catch (_: ReaderException) {
            null
        } finally {
            reader.reset()
        }
    }

    private fun finishCancelled() {
        if (delivered.compareAndSet(false, true)) {
            setResult(Activity.RESULT_CANCELED)
            finish()
        }
    }

    private fun finishError(message: String) {
        if (delivered.compareAndSet(false, true)) {
            setResult(RESULT_ERROR, Intent().putExtra(EXTRA_ERROR, message))
            finish()
        }
    }

    private fun dp(value: Int): Int =
        TypedValue.applyDimension(
            TypedValue.COMPLEX_UNIT_DIP,
            value.toFloat(),
            resources.displayMetrics,
        ).toInt()

    /** Semi-transparent scrim with a rounded viewfinder cutout and corner brackets. */
    private class ScannerOverlayView(context: Context) : View(context) {
        private val scrimPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            color = Color.argb(145, 0, 0, 0)
        }
        private val clearPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            xfermode = PorterDuffXfermode(PorterDuff.Mode.CLEAR)
        }
        private val cornerPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            color = Color.rgb(10, 132, 255)
            style = Paint.Style.STROKE
            strokeCap = Paint.Cap.ROUND
            strokeJoin = Paint.Join.ROUND
        }
        private val borderPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            color = Color.argb(90, 255, 255, 255)
            style = Paint.Style.STROKE
        }
        private val frameRect = RectF()
        private val density = context.resources.displayMetrics.density

        init {
            setLayerType(LAYER_TYPE_SOFTWARE, null)
            cornerPaint.strokeWidth = 3.5f * density
            borderPaint.strokeWidth = 1f * density
        }

        override fun onDraw(canvas: Canvas) {
            super.onDraw(canvas)
            val w = width.toFloat()
            val h = height.toFloat()
            if (w <= 0f || h <= 0f) return

            val boxSize = minOf(w * 0.68f, 260f * density)
            val left = (w - boxSize) / 2f
            val top = (h - boxSize) / 2f - 24f * density
            val radius = 20f * density
            frameRect.set(left, top, left + boxSize, top + boxSize)

            canvas.drawRect(0f, 0f, w, h, scrimPaint)
            canvas.drawRoundRect(frameRect, radius, radius, clearPaint)
            canvas.drawRoundRect(frameRect, radius, radius, borderPaint)

            // Draw crisp rounded corner brackets.
            val arm = 26f * density
            val r = frameRect
            // Top-left
            canvas.drawLine(r.left, r.top + radius, r.left, r.top + arm, cornerPaint)
            canvas.drawLine(r.left + radius, r.top, r.left + arm, r.top, cornerPaint)
            // Top-right
            canvas.drawLine(r.right, r.top + radius, r.right, r.top + arm, cornerPaint)
            canvas.drawLine(r.right - radius, r.top, r.right - arm, r.top, cornerPaint)
            // Bottom-left
            canvas.drawLine(r.left, r.bottom - radius, r.left, r.bottom - arm, cornerPaint)
            canvas.drawLine(r.left + radius, r.bottom, r.left + arm, r.bottom, cornerPaint)
            // Bottom-right
            canvas.drawLine(r.right, r.bottom - radius, r.right, r.bottom - arm, cornerPaint)
            canvas.drawLine(r.right - radius, r.bottom, r.right - arm, r.bottom, cornerPaint)
        }
    }
}
