package top.poecurrency.swhelper.service

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Intent
import android.content.pm.ServiceInfo
import android.content.res.Configuration
import android.graphics.Bitmap
import android.graphics.Rect
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.util.Base64
import android.util.Log
import android.widget.Toast
import androidx.core.app.NotificationCompat
import java.io.ByteArrayOutputStream
import kotlin.math.max
import kotlin.math.roundToInt
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import top.poecurrency.swhelper.MainActivity
import top.poecurrency.swhelper.R
import top.poecurrency.swhelper.capture.ScreenCaptureController
import top.poecurrency.swhelper.data.SettingsStore
import top.poecurrency.swhelper.data.SettingsValidation
import top.poecurrency.swhelper.network.SearchApi
import top.poecurrency.swhelper.network.SearchOutcome
import top.poecurrency.swhelper.overlay.BallState
import top.poecurrency.swhelper.overlay.BallWindow
import top.poecurrency.swhelper.overlay.TagResultWindow
import top.poecurrency.swhelper.overlay.TapCaptureOverlay
import top.poecurrency.swhelper.util.DebugArtifacts
import top.poecurrency.swhelper.util.DisplayGeometry
import top.poecurrency.swhelper.vision.CardBox
import top.poecurrency.swhelper.vision.CardFrameLocator

/**
 * Foreground service that owns the floating ball, one-shot target picking, screen capture,
 * image search and the label overlay. It is started from an Activity with a fresh
 * MediaProjection consent token and stops itself when the projection ends or the user stops it.
 */
class FloatingBallService : Service() {
    private val mainHandler = Handler(Looper.getMainLooper())
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private val locator = CardFrameLocator()

    private lateinit var settings: SettingsStore
    private var screenCapture: ScreenCaptureController? = null
    private var ballWindow: BallWindow? = null
    private var tapOverlay: TapCaptureOverlay? = null
    private var tagWindow: TagResultWindow? = null
    private var currentJob: Job? = null
    private var generation = 0L
    private var stopping = false

    override fun onCreate() {
        super.onCreate()
        settings = SettingsStore(this)
        createNotificationChannel()
        isRunning = true
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_STOP -> {
                stopSelf()
                return START_NOT_STICKY
            }

            ACTION_START -> {
                val resultData = intent.parcelableIntentExtra(EXTRA_RESULT_DATA)
                val resultCode = intent.getIntExtra(EXTRA_RESULT_CODE, 0)
                startForegroundCompat()

                if (screenCapture != null) return START_NOT_STICKY
                if (resultData == null) {
                    toastRes(R.string.toast_projection_failed)
                    stopSelf()
                    return START_NOT_STICKY
                }
                if (!android.provider.Settings.canDrawOverlays(this)) {
                    toastRes(R.string.toast_need_overlay)
                    stopSelf()
                    return START_NOT_STICKY
                }
                if (!initialize(resultCode, resultData)) {
                    toastRes(R.string.toast_projection_failed)
                    stopSelf()
                }
            }

            else -> {
                if (screenCapture == null) stopSelf()
            }
        }
        return START_NOT_STICKY
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        if (stopping) return
        Log.d(TAG, "onConfigurationChanged orientation=${newConfig.orientation}")
        // Rotation/foldable-size changes invalidate screen coordinates and the current anchor.
        // The MediaProjection controller resizes the existing VirtualDisplay on its own; here we
        // cancel transient UI and clamp the ball. Metrics can settle slightly after this callback,
        // so clamp once more shortly afterwards.
        handleDisplayChanged()
        mainHandler.postDelayed({
            if (!stopping) ballWindow?.onDisplayChanged()
        }, 350L)
    }

    override fun onDestroy() {
        stopping = true
        generation++
        currentJob?.cancel()
        currentJob = null
        mainHandler.removeCallbacksAndMessages(null)
        scope.cancel()

        tapOverlay?.cancel()
        tagWindow?.dismiss()
        ballWindow?.remove()

        screenCapture?.stop()
        screenCapture = null
        tapOverlay = null
        tagWindow = null
        ballWindow = null

        stopForeground(STOP_FOREGROUND_REMOVE)
        isRunning = false
        super.onDestroy()
    }

    private fun initialize(resultCode: Int, data: Intent): Boolean {
        val capture = try {
            ScreenCaptureController(
                context = applicationContext,
                onProjectionStopped = { handleProjectionStopped() },
                onDisplayChanged = { handleDisplayChanged() },
            )
        } catch (e: Exception) {
            Log.e(TAG, "create capture controller failed", e)
            return false
        }

        val started = try {
            capture.start(resultCode, data)
        } catch (e: Exception) {
            Log.e(TAG, "MediaProjection start failed", e)
            false
        }
        if (!started) {
            capture.stop()
            return false
        }
        screenCapture = capture
        tapOverlay = TapCaptureOverlay(this)
        tagWindow = TagResultWindow(this)

        val ball = BallWindow(this, settings) { onBallTapped() }
        if (!ball.show()) {
            screenCapture?.stop()
            screenCapture = null
            tapOverlay = null
            tagWindow = null
            return false
        }
        ballWindow = ball
        return true
    }

    private fun startForegroundCompat() {
        val notification = buildNotification()
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            startForeground(
                NOTIFICATION_ID,
                notification,
                ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PROJECTION,
            )
        } else {
            startForeground(NOTIFICATION_ID, notification)
        }
    }

    private fun buildNotification() = NotificationCompat.Builder(this, CHANNEL_ID)
        .setSmallIcon(R.drawable.ic_notification)
        .setContentTitle(getString(R.string.notification_title))
        .setContentText(getString(R.string.notification_text))
        .setStyle(
            NotificationCompat.BigTextStyle()
                .bigText(getString(R.string.notification_text)),
        )
        .setOngoing(true)
        .setOnlyAlertOnce(true)
        .setCategory(NotificationCompat.CATEGORY_SERVICE)
        .setPriority(NotificationCompat.PRIORITY_LOW)
        .setVisibility(NotificationCompat.VISIBILITY_PUBLIC)
        .setForegroundServiceBehavior(NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE)
        .setContentIntent(
            PendingIntent.getActivity(
                this,
                0,
                Intent(this, MainActivity::class.java).apply {
                    flags = Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
                },
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            ),
        )
        .addAction(
            R.drawable.ic_notification,
            getString(R.string.notification_stop),
            PendingIntent.getService(
                this,
                1,
                Intent(this, FloatingBallService::class.java).setAction(ACTION_STOP),
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            ),
        )
        .build()

    private fun createNotificationChannel() {
        val manager = getSystemService(NotificationManager::class.java)
        val channel = NotificationChannel(
            CHANNEL_ID,
            getString(R.string.notification_channel_name),
            NotificationManager.IMPORTANCE_LOW,
        ).apply {
            description = getString(R.string.notification_channel_desc)
            setShowBadge(false)
        }
        manager.createNotificationChannel(channel)
    }

    private fun onBallTapped() {
        if (stopping) return
        val overlay = tapOverlay ?: return
        if (overlay.isActive()) {
            overlay.cancel()
            ballWindow?.setState(BallState.IDLE)
            return
        }
        val capture = screenCapture
        if (capture == null || !capture.isActive()) {
            ballWindow?.setState(BallState.IDLE)
            return
        }

        // Tapping the ball discards any in-flight result and arms one pick.
        generation++
        currentJob?.cancel()
        currentJob = null
        tagWindow?.dismiss()
        ballWindow?.restoreAfterCapture()
        ballWindow?.setState(BallState.ARMED)

        val cancelRect: Rect = ballWindow?.bounds() ?: Rect()
        overlay.arm(
            cancelRect = cancelRect,
            timeoutMs = ARM_TIMEOUT_MS,
            onTap = { x, y -> onTargetTapped(x, y) },
            onCancel = {
                if (!stopping) {
                    ballWindow?.setState(BallState.IDLE)
                }
            },
        )
    }

    private fun onTargetTapped(rawX: Float, rawY: Float) {
        if (stopping) return
        val capture = screenCapture ?: return

        generation++
        val jobGeneration = generation
        currentJob?.cancel()
        currentJob = null
        tagWindow?.dismiss()

        val token = settings.token
        val baseUrl = settings.baseUrl
        if (token.isBlank()) {
            ballWindow?.setState(BallState.IDLE)
            toastRes(R.string.toast_need_token)
            return
        }
        if (!SettingsValidation.isValidBaseUrl(baseUrl)) {
            ballWindow?.setState(BallState.IDLE)
            Toast.makeText(this, R.string.settings_url_invalid, Toast.LENGTH_SHORT).show()
            return
        }

        val screen = DisplayGeometry.realSize(this)
        val tapX = rawX.roundToInt().coerceIn(0, (screen.width - 1).coerceAtLeast(0))
        val tapY = rawY.roundToInt().coerceIn(0, (screen.height - 1).coerceAtLeast(0))
        val debug = settings.debugSaveArtifacts

        ballWindow?.setState(BallState.BUSY)
        ballWindow?.hideForCapture()

        mainHandler.postDelayed({
            if (jobGeneration != generation || stopping) return@postDelayed
            if (!capture.isActive()) {
                ballWindow?.restoreAfterCapture()
                ballWindow?.clearBusy()
                return@postDelayed
            }
            currentJob = scope.launch {
                processTap(jobGeneration, tapX, tapY, baseUrl, token, debug)
            }
        }, CAPTURE_SETTLE_MS)
    }

    private suspend fun processTap(
        jobGeneration: Long,
        tapX: Int,
        tapY: Int,
        baseUrl: String,
        token: String,
        debug: Boolean,
    ) {
        var screenshot: Bitmap? = null
        try {
            screenshot = withContext(Dispatchers.IO) {
                screenCapture?.captureLatest()
            }
            if (jobGeneration != generation) return
            ballWindow?.restoreAfterCapture()
            val captured = screenshot
            if (captured == null) {
                showFailureAtTap(R.string.overlay_capture_failed, tapX, tapY, isError = true)
                return
            }

            val density = DisplayGeometry.density(this)
            val located = withContext(Dispatchers.Default) {
                locator.locate(captured, tapX, tapY, density)
            }
            if (jobGeneration != generation) return

            if (debug) {
                withContext(Dispatchers.IO) {
                    runCatching {
                        DebugArtifacts.saveCase(applicationContext, captured, tapX, tapY, located)
                    }.onFailure { Log.w(TAG, "debug artifact failed", it) }
                }
            }

            tagWindow?.showLoading(located.primary)

            val candidates = buildList {
                add(located.primary)
                located.alternate?.let { add(it) }
            }
            var lastOutcome: SearchOutcome? = null
            var matchedOutcome: SearchOutcome.Matched? = null
            var matchedBox: CardBox? = null

            for (candidate in candidates) {
                val imageBase64 = withContext(Dispatchers.Default) {
                    cropToBase64(captured, candidate)
                }
                var outcome = SearchApi.search(baseUrl, token, imageBase64)
                if (jobGeneration != generation) return
                if (outcome is SearchOutcome.NetworkError || outcome is SearchOutcome.ServerError) {
                    // Network hiccups and 5xx are worth one retry; 4xx (bad token/image) are not.
                    delay(300L)
                    if (jobGeneration != generation) return
                    outcome = SearchApi.search(baseUrl, token, imageBase64)
                    if (jobGeneration != generation) return
                }
                lastOutcome = outcome
                if (outcome is SearchOutcome.Matched) {
                    matchedOutcome = outcome
                    matchedBox = candidate
                    break
                }
                if (outcome !is SearchOutcome.NoMatch) break
            }

            if (jobGeneration != generation) return
            val durationMs = settings.durationSeconds * 1000L
            if (matchedOutcome != null) {
                val anchor = matchedBox ?: located.primary
                val labels = matchedOutcome.labels
                if (labels.isEmpty()) {
                    tagWindow?.showMessage(
                        getString(R.string.overlay_no_tags),
                        anchor,
                        durationMs,
                    )
                } else {
                    tagWindow?.showLabels(labels, anchor, durationMs)
                }
            } else {
                showOutcomeFailure(lastOutcome, located.primary)
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            Log.e(TAG, "processTap failed", e)
            if (jobGeneration == generation) {
                ballWindow?.restoreAfterCapture()
                showFailureAtTap(R.string.overlay_error_generic, tapX, tapY, isError = true)
            }
        } finally {
            if (jobGeneration == generation) {
                ballWindow?.clearBusy()
            }
            screenshot?.let {
                if (!it.isRecycled) it.recycle()
            }
        }
    }

    private fun showOutcomeFailure(outcome: SearchOutcome?, anchor: CardBox) {
        val messageRes = when (outcome) {
            is SearchOutcome.AuthError -> R.string.overlay_error_token
            is SearchOutcome.NetworkError -> R.string.overlay_error_network
            is SearchOutcome.ServerError -> R.string.overlay_error_server
            is SearchOutcome.InvalidImage -> R.string.overlay_error_image
            is SearchOutcome.ParseError -> R.string.overlay_error_generic
            SearchOutcome.BadConfig -> R.string.overlay_error_generic
            null -> R.string.overlay_error_generic
            is SearchOutcome.NoMatch -> R.string.overlay_unrecognized
            is SearchOutcome.Matched -> return
        }
        tagWindow?.showMessage(
            message = getString(messageRes),
            anchor = anchor,
            durationMs = ERROR_DISPLAY_MS,
            isError = outcome != null && outcome !is SearchOutcome.NoMatch,
        )
    }

    private fun showFailureAtTap(messageRes: Int, tapX: Int, tapY: Int, isError: Boolean) {
        val screen = DisplayGeometry.realSize(this)
        val density = DisplayGeometry.density(this)
        val anchor = locator.fallbackBox(tapX, tapY, screen.width, screen.height, density)
        tagWindow?.showMessage(
            message = getString(messageRes),
            anchor = anchor,
            durationMs = ERROR_DISPLAY_MS,
            isError = isError,
        )
    }

    private fun cropToBase64(screenshot: Bitmap, box: CardBox): String {
        val clamped = box.clamp(screenshot.width, screenshot.height)
        var crop = Bitmap.createBitmap(
            screenshot,
            clamped.left,
            clamped.top,
            clamped.width,
            clamped.height,
        )
        try {
            val longEdge = max(crop.width, crop.height)
            if (longEdge > MAX_SEARCH_EDGE) {
                val scale = MAX_SEARCH_EDGE.toFloat() / longEdge
                val scaled = Bitmap.createScaledBitmap(
                    crop,
                    (crop.width * scale).roundToInt().coerceAtLeast(1),
                    (crop.height * scale).roundToInt().coerceAtLeast(1),
                    true,
                )
                crop.recycle()
                crop = scaled
            }
            val output = ByteArrayOutputStream()
            crop.compress(Bitmap.CompressFormat.PNG, 100, output)
            return "data:image/png;base64," +
                Base64.encodeToString(output.toByteArray(), Base64.NO_WRAP)
        } finally {
            if (!crop.isRecycled) crop.recycle()
        }
    }

    private fun handleDisplayChanged() {
        if (stopping) return
        generation++
        currentJob?.cancel()
        currentJob = null
        tapOverlay?.cancel()
        tagWindow?.dismiss()
        ballWindow?.restoreAfterCapture()
        ballWindow?.setState(BallState.IDLE)
        ballWindow?.onDisplayChanged()
    }

    private fun handleProjectionStopped() {
        if (stopping) return
        Toast.makeText(this, R.string.toast_projection_stopped, Toast.LENGTH_SHORT).show()
        stopping = true
        stopSelf()
    }

    private fun toastRes(resId: Int) {
        Toast.makeText(this, resId, Toast.LENGTH_SHORT).show()
    }

    private fun Intent.parcelableIntentExtra(name: String): Intent? {
        return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            getParcelableExtra(name, Intent::class.java)
        } else {
            @Suppress("DEPRECATION")
            getParcelableExtra(name)
        }
    }

    companion object {
        const val ACTION_START = "top.poecurrency.swhelper.action.START"
        const val ACTION_STOP = "top.poecurrency.swhelper.action.STOP"
        const val EXTRA_RESULT_CODE = "result_code"
        const val EXTRA_RESULT_DATA = "result_data"

        private const val TAG = "SwHelperService"
        private const val CHANNEL_ID = "floating_ball"
        private const val NOTIFICATION_ID = 1001
        private const val ARM_TIMEOUT_MS = 5_000L
        private const val CAPTURE_SETTLE_MS = 120L
        private const val ERROR_DISPLAY_MS = 3_000L
        private const val MAX_SEARCH_EDGE = 512

        @Volatile
        var isRunning: Boolean = false
            private set
    }
}
