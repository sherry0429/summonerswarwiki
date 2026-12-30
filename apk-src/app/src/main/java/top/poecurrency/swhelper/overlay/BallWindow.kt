package top.poecurrency.swhelper.overlay

import android.content.Context
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.PixelFormat
import android.graphics.Rect
import android.graphics.RectF
import android.os.Build
import android.view.Gravity
import android.view.MotionEvent
import android.view.View
import android.view.ViewConfiguration
import android.view.WindowManager
import androidx.core.content.ContextCompat
import kotlin.math.hypot
import kotlin.math.min
import top.poecurrency.swhelper.R
import top.poecurrency.swhelper.data.SettingsStore
import top.poecurrency.swhelper.util.DisplayGeometry

enum class BallState { IDLE, ARMED, BUSY }

/**
 * Black circular floating ball with an orange button. It can be dragged and snaps to the
 * nearest horizontal edge; tapping it asks the service to start one-shot target picking.
 */
class BallWindow(
    private val context: Context,
    private val settings: SettingsStore,
    private val onTap: () -> Unit,
) {
    private val windowManager = context.getSystemService(WindowManager::class.java)
    private val density = DisplayGeometry.density(context)
    private val ballSize = (BALL_SIZE_DP * density).toInt().coerceAtLeast(1)
    private var view: BallView? = null
    private var params: WindowManager.LayoutParams? = null

    fun show(): Boolean {
        if (view != null) return true

        val screen = DisplayGeometry.realSize(context)
        val maxX = (screen.width - ballSize).coerceAtLeast(0)
        val maxY = (screen.height - ballSize).coerceAtLeast(0)
        val defaultX = maxX - (BALL_EDGE_MARGIN_DP * density).toInt()
        val defaultY = (screen.height - ballSize - (BALL_BOTTOM_MARGIN_DP * density).toInt())
            .coerceAtLeast(0)
        val savedX = settings.ballX
        val savedY = settings.ballY
        val x = if (savedX == Int.MIN_VALUE) defaultX else savedX
        val y = if (savedY == Int.MIN_VALUE) defaultY else savedY

        val layoutParams = WindowManager.LayoutParams(
            ballSize,
            ballSize,
            WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY,
            WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE or
                WindowManager.LayoutParams.FLAG_NOT_TOUCH_MODAL or
                WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN or
                WindowManager.LayoutParams.FLAG_LAYOUT_NO_LIMITS,
            PixelFormat.TRANSLUCENT,
        ).apply {
            gravity = Gravity.TOP or Gravity.START
            this.x = x.coerceIn(0, maxX)
            this.y = y.coerceIn(0, maxY)
            title = "swhelper-ball"
        }

        val ball = BallView(context).apply {
            contentDescription = context.getString(R.string.app_name)
            importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_YES
            isClickable = true
            setOnTouchListener(createTouchListener(this, layoutParams))
        }

        return try {
            windowManager.addView(ball, layoutParams)
            view = ball
            params = layoutParams
            true
        } catch (e: Exception) {
            false
        }
    }

    fun remove() {
        val current = view ?: return
        persistPosition()
        view = null
        params = null
        try {
            windowManager.removeViewImmediate(current)
        } catch (_: Exception) {
        }
    }

    fun setState(state: BallState) {
        view?.state = state
    }

    fun clearBusy() {
        if (view?.state == BallState.BUSY) {
            view?.state = BallState.IDLE
        }
    }

    fun hideForCapture() {
        val ball = view ?: return
        ball.alpha = 0f
        ball.invalidate()
    }

    fun restoreAfterCapture() {
        view?.alpha = 1f
    }

    fun bounds(): Rect {
        val p = params ?: return Rect()
        return Rect(p.x, p.y, p.x + ballSize, p.y + ballSize)
    }

    fun onDisplayChanged() {
        val current = view ?: return
        val p = params ?: return
        val screen = DisplayGeometry.realSize(context)
        val maxX = (screen.width - ballSize).coerceAtLeast(0)
        val maxY = (screen.height - ballSize).coerceAtLeast(0)
        p.x = p.x.coerceIn(0, maxX)
        p.y = p.y.coerceIn(0, maxY)
        try {
            windowManager.updateViewLayout(current, p)
        } catch (_: Exception) {
        }
        persistPosition()
    }

    private fun createTouchListener(ball: BallView, layoutParams: WindowManager.LayoutParams): View.OnTouchListener {
        val touchSlop = ViewConfiguration.get(context).scaledTouchSlop
        var startRawX = 0f
        var startRawY = 0f
        var startWindowX = 0
        var startWindowY = 0
        var dragging = false

        return View.OnTouchListener { touched, event ->
            when (event.actionMasked) {
                MotionEvent.ACTION_DOWN -> {
                    startRawX = event.rawX
                    startRawY = event.rawY
                    startWindowX = layoutParams.x
                    startWindowY = layoutParams.y
                    dragging = false
                    true
                }

                MotionEvent.ACTION_MOVE -> {
                    val dx = event.rawX - startRawX
                    val dy = event.rawY - startRawY
                    if (!dragging && hypot(dx.toDouble(), dy.toDouble()) > touchSlop) {
                        dragging = true
                    }
                    if (dragging) {
                        val screen = DisplayGeometry.realSize(context)
                        val maxX = (screen.width - ballSize).coerceAtLeast(0)
                        val maxY = (screen.height - ballSize).coerceAtLeast(0)
                        val newX = (startWindowX + dx.toInt()).coerceIn(0, maxX)
                        val newY = (startWindowY + dy.toInt()).coerceIn(0, maxY)
                        if (newX != layoutParams.x || newY != layoutParams.y) {
                            layoutParams.x = newX
                            layoutParams.y = newY
                            try {
                                windowManager.updateViewLayout(touched, layoutParams)
                            } catch (_: Exception) {
                            }
                        }
                    }
                    true
                }

                MotionEvent.ACTION_UP -> {
                    if (dragging) {
                        snapToNearestEdge(layoutParams)
                        persistPosition()
                    } else {
                        ball.performClick()
                        onTap()
                    }
                    true
                }

                MotionEvent.ACTION_CANCEL -> {
                    if (dragging) {
                        persistPosition()
                    }
                    true
                }

                else -> false
            }
        }
    }

    private fun snapToNearestEdge(layoutParams: WindowManager.LayoutParams) {
        val screen = DisplayGeometry.realSize(context)
        val maxX = (screen.width - ballSize).coerceAtLeast(0)
        val center = layoutParams.x + ballSize / 2f
        layoutParams.x = if (center < screen.width / 2f) 0 else maxX
        val current = view ?: return
        try {
            windowManager.updateViewLayout(current, layoutParams)
        } catch (_: Exception) {
        }
    }

    private fun persistPosition() {
        val p = params ?: return
        settings.ballX = p.x
        settings.ballY = p.y
    }

    private companion object {
        const val BALL_SIZE_DP = 60f
        const val BALL_EDGE_MARGIN_DP = 16f
        const val BALL_BOTTOM_MARGIN_DP = 96f
    }
}

/**
 * Draws the ball directly so there is no asset scaling ambiguity. Black disc, orange centre
 * button, white target glyph. ARMED shows an orange outline; BUSY shows an arc outline.
 */
class BallView(context: Context) : View(context) {
    private val density = resources.displayMetrics.density
    private val blackPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = Color.parseColor("#FF0B0B0B")
        style = Paint.Style.FILL
    }
    private val orangePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = ContextCompat.getColor(context, R.color.orange)
        style = Paint.Style.FILL
    }
    private val orangeStrokePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = ContextCompat.getColor(context, R.color.orange)
        style = Paint.Style.STROKE
        strokeWidth = 2.5f * density
    }
    private val whiteStrokePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = Color.WHITE
        style = Paint.Style.STROKE
        strokeWidth = 1.8f * density
    }
    private val whiteFillPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = Color.WHITE
        style = Paint.Style.FILL
    }
    private val subtleBorderPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = Color.parseColor("#66FF8A00")
        style = Paint.Style.STROKE
        strokeWidth = 1f * density
    }

    var state: BallState = BallState.IDLE
        set(value) {
            field = value
            invalidate()
        }

    override fun onDraw(canvas: Canvas) {
        super.onDraw(canvas)
        val size = min(width, height).toFloat()
        if (size <= 0f) return
        val cx = width / 2f
        val cy = height / 2f
        val outerRadius = size / 2f - 1f * density
        canvas.drawCircle(cx, cy, outerRadius, blackPaint)
        canvas.drawCircle(cx, cy, outerRadius, subtleBorderPaint)

        val buttonRadius = outerRadius * 0.56f
        canvas.drawCircle(cx, cy, buttonRadius, orangePaint)

        val glyphRadius = outerRadius * 0.27f
        canvas.drawCircle(cx, cy, glyphRadius, whiteStrokePaint)
        canvas.drawCircle(cx, cy, outerRadius * 0.08f, whiteFillPaint)

        when (state) {
            BallState.ARMED -> {
                canvas.drawCircle(cx, cy, outerRadius - 2.2f * density, orangeStrokePaint)
            }

            BallState.BUSY -> {
                val rect = RectF(cx - outerRadius, cy - outerRadius, cx + outerRadius, cy + outerRadius)
                canvas.drawArc(rect, -90f, 290f, false, orangeStrokePaint)
            }

            BallState.IDLE -> Unit
        }
    }
}
