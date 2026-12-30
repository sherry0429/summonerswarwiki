package top.poecurrency.swhelper.overlay

import android.content.Context
import android.graphics.Color
import android.graphics.PixelFormat
import android.graphics.Rect
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.view.Gravity
import android.view.MotionEvent
import android.view.View
import android.view.ViewConfiguration
import android.view.WindowManager
import kotlin.math.hypot
import top.poecurrency.swhelper.R
import top.poecurrency.swhelper.util.DisplayGeometry

/**
 * Full-screen, transparent, touchable overlay used for exactly one tap. It is added only after
 * the ball is tapped, so normal gameplay touches are unaffected while the ball is idle.
 * The touch that picks the target is consumed and not forwarded to the app below.
 */
class TapCaptureOverlay(private val context: Context) {
    private val windowManager = context.getSystemService(WindowManager::class.java)
    private val handler = Handler(Looper.getMainLooper())
    private val touchSlop = ViewConfiguration.get(context).scaledTouchSlop

    private var active = false
    private var view: View? = null
    private var tapRect: Rect = Rect()
    private var onTap: ((Float, Float) -> Unit)? = null
    private var onCancel: (() -> Unit)? = null
    private var timeoutRunnable: Runnable? = null

    fun isActive(): Boolean = active

    fun arm(
        cancelRect: Rect,
        timeoutMs: Long,
        onTap: (Float, Float) -> Unit,
        onCancel: () -> Unit,
    ) {
        cancel()
        val screen = DisplayGeometry.realSize(context)
        val layoutParams = WindowManager.LayoutParams(
            screen.width,
            screen.height,
            WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY,
            WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE or
                WindowManager.LayoutParams.FLAG_NOT_TOUCH_MODAL or
                WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN or
                WindowManager.LayoutParams.FLAG_LAYOUT_NO_LIMITS,
            PixelFormat.TRANSLUCENT,
        ).apply {
            gravity = Gravity.TOP or Gravity.START
            x = 0
            y = 0
            title = "swhelper-tap"
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                layoutInDisplayCutoutMode =
                    WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_ALWAYS
            }
        }

        val interceptView = View(context).apply {
            setBackgroundColor(Color.TRANSPARENT)
            isClickable = true
            contentDescription = context.getString(
                R.string.overlay_hint,
            )
        }

        this.tapRect = Rect(cancelRect)
        this.onTap = onTap
        this.onCancel = onCancel

        var downX = 0f
        var downY = 0f
        var downAt = 0L
        var handled = false

        interceptView.setOnTouchListener { _, event ->
            if (handled) return@setOnTouchListener true
            when (event.actionMasked) {
                MotionEvent.ACTION_DOWN -> {
                    downX = event.rawX
                    downY = event.rawY
                    downAt = SystemClock.elapsedRealtime()
                    true
                }

                MotionEvent.ACTION_MOVE -> {
                    if (event.pointerCount > 1 ||
                        hypot((event.rawX - downX).toDouble(), (event.rawY - downY).toDouble()) > touchSlop
                    ) {
                        handled = true
                        finishCancel()
                    }
                    true
                }

                MotionEvent.ACTION_UP -> {
                    if (handled) return@setOnTouchListener true
                    handled = true
                    if (event.pointerCount > 1 ||
                        SystemClock.elapsedRealtime() - downAt > MAX_TAP_MS
                    ) {
                        finishCancel()
                        return@setOnTouchListener true
                    }
                    val rx = event.rawX
                    val ry = event.rawY
                    if (tapRect.contains(rx.toInt(), ry.toInt())) {
                        finishCancel()
                    } else {
                        finishTap(rx, ry)
                    }
                    true
                }

                MotionEvent.ACTION_CANCEL -> {
                    if (!handled) {
                        handled = true
                        finishCancel()
                    }
                    true
                }

                else -> false
            }
        }

        try {
            windowManager.addView(interceptView, layoutParams)
        } catch (e: Exception) {
            this.onTap = null
            this.onCancel = null
            handled = true
            onCancel()
            return
        }

        view = interceptView
        active = true
        val timeout = Runnable {
            if (active) {
                finishCancel()
            }
        }
        timeoutRunnable = timeout
        handler.postDelayed(timeout, timeoutMs)
    }

    /** Removes the layer without invoking callbacks. Used on service shutdown/display change. */
    fun cancel() {
        handler.removeCallbacksAndMessages(null)
        timeoutRunnable = null
        val current = view
        view = null
        active = false
        onTap = null
        onCancel = null
        if (current != null) {
            try {
                windowManager.removeViewImmediate(current)
            } catch (_: Exception) {
            }
        }
    }

    private fun removeLayer() {
        timeoutRunnable?.let { handler.removeCallbacks(it) }
        timeoutRunnable = null
        val current = view
        view = null
        active = false
        if (current != null) {
            try {
                windowManager.removeViewImmediate(current)
            } catch (_: Exception) {
            }
        }
    }

    private fun finishTap(x: Float, y: Float) {
        val callback = onTap
        onTap = null
        onCancel = null
        removeLayer()
        callback?.invoke(x, y)
    }

    private fun finishCancel() {
        val callback = onCancel
        onTap = null
        onCancel = null
        removeLayer()
        callback?.invoke()
    }

    private companion object {
        const val MAX_TAP_MS = 500L
    }
}
