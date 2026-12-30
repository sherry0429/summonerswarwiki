package top.poecurrency.swhelper.overlay

import android.content.Context
import android.graphics.PixelFormat
import android.graphics.Typeface
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.WindowManager
import android.widget.LinearLayout
import android.widget.TextView
import androidx.core.content.ContextCompat
import kotlin.math.min
import kotlin.math.roundToInt
import top.poecurrency.swhelper.R
import top.poecurrency.swhelper.util.DisplayGeometry
import top.poecurrency.swhelper.vision.CardBox

/**
 * Non-focusable, non-touchable label overlay. The window is only as large as the label so it
 * leaves the rest of the screen untouched. FLAG_NOT_TOUCHABLE means the system forwards touches
 * to the app below; the window alpha is kept at the Android 12+ untrusted-touch threshold (0.8)
 * so touches passing through the label area are not blocked on newer releases.
 */
class TagResultWindow(private val context: Context) {
    private val windowManager = context.getSystemService(WindowManager::class.java)
    private val handler = Handler(Looper.getMainLooper())
    private val density = DisplayGeometry.density(context)

    private var rootView: View? = null
    private var dismissRunnable: Runnable? = null
    private var showing = false

    fun isShowing(): Boolean = showing

    fun showLoading(anchor: CardBox) {
        showInternal(
            text = context.getString(R.string.overlay_loading),
            anchor = anchor,
            textColor = ContextCompat.getColor(context, R.color.text_primary),
            bold = false,
            durationMs = 0L,
        )
    }

    fun showLabels(labels: List<String>, anchor: CardBox, durationMs: Long) {
        val text = labels.joinToString(separator = "\n") { "• $it" }
        showInternal(
            text = text,
            anchor = anchor,
            textColor = ContextCompat.getColor(context, R.color.orange),
            bold = true,
            durationMs = durationMs,
        )
    }

    fun showMessage(
        message: String,
        anchor: CardBox,
        durationMs: Long,
        isError: Boolean = false,
    ) {
        showInternal(
            text = message,
            anchor = anchor,
            textColor = if (isError) {
                ContextCompat.getColor(context, R.color.error)
            } else {
                ContextCompat.getColor(context, R.color.text_primary)
            },
            bold = false,
            durationMs = durationMs,
        )
    }

    fun dismiss() {
        dismissRunnable?.let { handler.removeCallbacks(it) }
        dismissRunnable = null
        val root = rootView
        rootView = null
        showing = false
        if (root != null) {
            try {
                windowManager.removeViewImmediate(root)
            } catch (_: Exception) {
            }
        }
    }

    private fun showInternal(
        text: String,
        anchor: CardBox,
        textColor: Int,
        bold: Boolean,
        durationMs: Long,
    ) {
        dismiss()
        if (text.isBlank()) return

        val screen = DisplayGeometry.realSize(context)
        if (screen.width <= 0 || screen.height <= 0) return

        val container = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            background = ContextCompat.getDrawable(context, R.drawable.bg_tag_container)
            setPadding(dp(12f), dp(10f), dp(12f), dp(10f))
            clipToPadding = false
        }

        val maxContainerWidth = min(screen.width * 0.86f, 360f * density).roundToInt()
            .coerceAtLeast(dp(96f))
        val maxTextWidth = (maxContainerWidth - dp(24f)).coerceAtLeast(dp(60f))

        val content = TextView(context).apply {
            this.text = text
            setTextColor(textColor)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
            typeface = if (bold) Typeface.DEFAULT_BOLD else Typeface.DEFAULT
            maxWidth = maxTextWidth
            includeFontPadding = false
            setLineSpacing(dp(4f).toFloat(), 1f)
        }
        container.addView(content)

        val widthSpec = View.MeasureSpec.makeMeasureSpec(maxContainerWidth, View.MeasureSpec.AT_MOST)
        val heightSpec = View.MeasureSpec.makeMeasureSpec(0, View.MeasureSpec.UNSPECIFIED)
        container.measure(widthSpec, heightSpec)
        val measuredWidth = container.measuredWidth.coerceAtLeast(1)
        val measuredHeight = container.measuredHeight.coerceAtLeast(1)

        val gap = dp(10f)
        val edgeMargin = dp(8f)
        val topLimit = DisplayGeometry.statusBarHeight(context) + edgeMargin
        val bottomLimit = screen.height - DisplayGeometry.navigationBarHeight(context) - edgeMargin

        val maxX = (screen.width - measuredWidth - edgeMargin).coerceAtLeast(edgeMargin)
        val x = (anchor.centerX - measuredWidth / 2f).roundToInt().coerceIn(edgeMargin, maxX)

        // Requirement: labels go above the card. Only fall back below if there is no room above.
        var y = anchor.top - gap - measuredHeight
        if (y < topLimit) {
            val below = anchor.bottom + gap
            y = if (below + measuredHeight <= bottomLimit) below else topLimit
        }
        val maxY = (bottomLimit - measuredHeight).coerceAtLeast(topLimit)
        y = y.coerceIn(topLimit, maxY)

        val layoutParams = WindowManager.LayoutParams(
            measuredWidth,
            measuredHeight,
            WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY,
            WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE or
                WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE or
                WindowManager.LayoutParams.FLAG_NOT_TOUCH_MODAL or
                WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN or
                WindowManager.LayoutParams.FLAG_LAYOUT_NO_LIMITS,
            PixelFormat.TRANSLUCENT,
        ).apply {
            gravity = Gravity.TOP or Gravity.START
            this.x = x
            this.y = y
            title = "swhelper-tags"
            // Android 12+ only forwards touches through a non-touchable overlay when its
            // opacity is <= 0.8. Keep it at the threshold while staying fully legible.
            alpha = 0.8f
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                layoutInDisplayCutoutMode =
                    WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_ALWAYS
            }
        }

        try {
            windowManager.addView(container, layoutParams)
        } catch (e: Exception) {
            return
        }

        rootView = container
        showing = true
        if (durationMs > 0L) {
            val runnable = Runnable {
                if (rootView === container) {
                    dismiss()
                }
            }
            dismissRunnable = runnable
            handler.postDelayed(runnable, durationMs)
        }
    }

    private fun dp(value: Float): Int = (value * density).roundToInt()
}
