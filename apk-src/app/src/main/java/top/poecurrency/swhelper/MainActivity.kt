package top.poecurrency.swhelper

import android.Manifest
import android.content.ActivityNotFoundException
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Color
import android.media.projection.MediaProjectionConfig
import android.media.projection.MediaProjectionManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.PowerManager
import android.provider.Settings
import android.widget.Toast
import androidx.activity.SystemBarStyle
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.appcompat.app.AppCompatActivity
import androidx.core.content.ContextCompat
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.updatePadding
import top.poecurrency.swhelper.data.SettingsStore
import top.poecurrency.swhelper.data.SettingsValidation
import top.poecurrency.swhelper.databinding.ActivityMainBinding
import top.poecurrency.swhelper.service.FloatingBallService

class MainActivity : AppCompatActivity() {
    private lateinit var binding: ActivityMainBinding
    private lateinit var settings: SettingsStore
    private var pendingStartAfterNotification = false
    private val uiRefreshHandler = Handler(Looper.getMainLooper())
    private val uiRefreshRunnable = object : Runnable {
        override fun run() {
            if (isFinishing || isDestroyed) return
            refreshUi()
            uiRefreshHandler.postDelayed(this, 1_000L)
        }
    }

    private val projectionLauncher = registerForActivityResult(
        ActivityResultContracts.StartActivityForResult(),
    ) { result ->
        if (result.resultCode == RESULT_OK && result.data != null) {
            startFloatingService(result.resultCode, result.data!!)
        } else {
            toastRes(R.string.toast_projection_cancelled)
        }
        refreshUiDelayed(300)
    }

    private val notificationPermissionLauncher = registerForActivityResult(
        ActivityResultContracts.RequestPermission(),
    ) { granted ->
        settings.notificationRequested = true
        val shouldStart = pendingStartAfterNotification
        pendingStartAfterNotification = false
        if (shouldStart) {
            if (granted) {
                launchProjection()
            } else {
                toastRes(R.string.toast_need_notification)
            }
        }
        refreshUi()
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge(
            statusBarStyle = SystemBarStyle.dark(Color.TRANSPARENT),
            navigationBarStyle = SystemBarStyle.dark(Color.TRANSPARENT),
        )
        binding = ActivityMainBinding.inflate(layoutInflater)
        setContentView(binding.root)
        settings = SettingsStore(this)
        applyInsets()
        bindActions()
    }

    override fun onResume() {
        super.onResume()
        refreshUi()
        uiRefreshHandler.removeCallbacks(uiRefreshRunnable)
        uiRefreshHandler.postDelayed(uiRefreshRunnable, 1_000L)
    }

    override fun onPause() {
        super.onPause()
        uiRefreshHandler.removeCallbacks(uiRefreshRunnable)
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (hasFocus) {
            refreshUi()
        }
    }

    private fun applyInsets() {
        val basePadding = (20 * resources.displayMetrics.density).toInt()
        ViewCompat.setOnApplyWindowInsetsListener(binding.mainContent) { view, insets ->
            val bars = insets.getInsets(
                WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout(),
            )
            view.updatePadding(
                left = basePadding + bars.left,
                top = basePadding + bars.top,
                right = basePadding + bars.right,
                bottom = basePadding + bars.bottom,
            )
            insets
        }
        ViewCompat.requestApplyInsets(binding.mainContent)
    }

    private fun bindActions() {
        binding.overlayAction.setOnClickListener {
            openOverlaySettings()
        }
        binding.notificationAction.setOnClickListener {
            onNotificationAction()
        }
        binding.batteryAction.setOnClickListener {
            openBatteryOptimizationSettings()
        }
        binding.tokenAction.setOnClickListener {
            openSettings()
        }
        binding.settingsButton.setOnClickListener {
            openSettings()
        }
        binding.startButton.setOnClickListener {
            if (FloatingBallService.isRunning) {
                stopService(Intent(this, FloatingBallService::class.java))
                refreshUiDelayed(250)
            } else {
                requestStart()
            }
        }
    }

    private fun refreshUi() {
        if (!::binding.isInitialized) return

        val overlayGranted = Settings.canDrawOverlays(this)
        binding.overlayStatus.text = getString(
            if (overlayGranted) R.string.status_granted else R.string.status_not_granted,
        )
        binding.overlayStatus.setTextColor(
            ContextCompat.getColor(
                this,
                if (overlayGranted) R.color.success else R.color.error,
            ),
        )
        binding.overlayAction.text = getString(
            if (overlayGranted) R.string.action_permission_settings else R.string.action_grant,
        )

        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) {
            binding.notificationStatus.text = getString(R.string.status_not_needed)
            binding.notificationStatus.setTextColor(
                ContextCompat.getColor(this, R.color.text_secondary),
            )
            binding.notificationAction.isEnabled = true
            binding.notificationAction.text = getString(R.string.action_open_notification_settings)
        } else {
            val notificationGranted = hasNotificationPermission()
            binding.notificationStatus.text = getString(
                if (notificationGranted) R.string.status_granted else R.string.status_not_granted,
            )
            binding.notificationStatus.setTextColor(
                ContextCompat.getColor(
                    this,
                    if (notificationGranted) R.color.success else R.color.error,
                ),
            )
            binding.notificationAction.isEnabled = true
            binding.notificationAction.text = getString(
                if (notificationGranted) {
                    R.string.action_open_notification_settings
                } else {
                    R.string.action_grant
                },
            )
        }

        val powerManager = getSystemService(PowerManager::class.java)
        val ignoringBattery = powerManager?.isIgnoringBatteryOptimizations(packageName) == true
        binding.batteryStatus.text = getString(
            if (ignoringBattery) {
                R.string.status_ignoring_battery
            } else {
                R.string.status_battery_not_ignored
            },
        )
        binding.batteryStatus.setTextColor(
            ContextCompat.getColor(
                this,
                if (ignoringBattery) R.color.success else R.color.text_secondary,
            ),
        )
        binding.batteryAction.text = getString(R.string.action_ignore_battery)

        val configured = settings.isConfigured()
        binding.tokenStatus.text = getString(
            if (configured) R.string.status_token_ready else R.string.status_token_missing,
        )
        binding.tokenStatus.setTextColor(
            ContextCompat.getColor(
                this,
                if (configured) R.color.success else R.color.error,
            ),
        )
        binding.tokenAction.text = getString(R.string.action_configure)

        val running = FloatingBallService.isRunning
        binding.serviceStatus.text = getString(
            if (running) R.string.service_running else R.string.service_stopped,
        )
        binding.serviceStatus.setTextColor(
            ContextCompat.getColor(
                this,
                if (running) R.color.success else R.color.text_secondary,
            ),
        )
        binding.startButton.text = getString(
            if (running) R.string.action_stop else R.string.action_start,
        )
    }

    private fun refreshUiDelayed(delayMs: Long) {
        binding.startButton.postDelayed({
            if (!isDestroyed) refreshUi()
        }, delayMs)
    }

    private fun requestStart() {
        if (!Settings.canDrawOverlays(this)) {
            toastRes(R.string.toast_need_overlay)
            openOverlaySettings()
            return
        }
        if (settings.token.isBlank()) {
            toastRes(R.string.toast_need_token)
            openSettings()
            return
        }
        if (!SettingsValidation.isValidBaseUrl(settings.baseUrl)) {
            Toast.makeText(this, R.string.settings_url_invalid, Toast.LENGTH_SHORT).show()
            openSettings()
            return
        }

        if (!hasNotificationPermission()) {
            if (settings.notificationRequested &&
                !shouldShowRequestPermissionRationale(Manifest.permission.POST_NOTIFICATIONS)
            ) {
                toastRes(R.string.toast_need_notification)
                openNotificationSettings()
            } else {
                pendingStartAfterNotification = true
                notificationPermissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
            }
            return
        }

        launchProjection()
    }

    private fun launchProjection() {
        val manager = getSystemService(MediaProjectionManager::class.java)
        try {
            val intent = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
                // Android 14+ lets the user choose between one app and the whole display. This
                // tool must capture the game, not just this app, so request the default display.
                manager.createScreenCaptureIntent(
                    MediaProjectionConfig.createConfigForDefaultDisplay(),
                )
            } else {
                manager.createScreenCaptureIntent()
            }
            projectionLauncher.launch(intent)
        } catch (e: Exception) {
            toastRes(R.string.toast_projection_failed)
            refreshUi()
        }
    }

    private fun startFloatingService(resultCode: Int, data: Intent) {
        val intent = Intent(this, FloatingBallService::class.java).apply {
            action = FloatingBallService.ACTION_START
            putExtra(FloatingBallService.EXTRA_RESULT_CODE, resultCode)
            putExtra(FloatingBallService.EXTRA_RESULT_DATA, data)
        }
        try {
            ContextCompat.startForegroundService(this, intent)
            refreshUiDelayed(400)
        } catch (e: Exception) {
            toastRes(R.string.toast_projection_failed)
        }
    }

    private fun onNotificationAction() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) {
            openNotificationSettings()
            return
        }
        if (hasNotificationPermission()) {
            openNotificationSettings()
            return
        }
        if (settings.notificationRequested &&
            !shouldShowRequestPermissionRationale(Manifest.permission.POST_NOTIFICATIONS)
        ) {
            openNotificationSettings()
        } else {
            pendingStartAfterNotification = false
            notificationPermissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
        }
    }

    private fun hasNotificationPermission(): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) return true
        return ContextCompat.checkSelfPermission(
            this,
            Manifest.permission.POST_NOTIFICATIONS,
        ) == PackageManager.PERMISSION_GRANTED
    }

    private fun openOverlaySettings() {
        val packageUri = Uri.parse("package:$packageName")
        val intent = Intent(Settings.ACTION_MANAGE_OVERLAY_PERMISSION, packageUri)
        try {
            startActivity(intent)
        } catch (e: ActivityNotFoundException) {
            try {
                startActivity(Intent(Settings.ACTION_MANAGE_OVERLAY_PERMISSION))
            } catch (_: ActivityNotFoundException) {
                toastRes(R.string.toast_need_overlay)
            }
        }
    }

    private fun openNotificationSettings() {
        val intent = Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).apply {
            putExtra(Settings.EXTRA_APP_PACKAGE, packageName)
        }
        try {
            startActivity(intent)
        } catch (e: ActivityNotFoundException) {
            openAppDetailsSettings()
        }
    }

    private fun openAppDetailsSettings() {
        try {
            startActivity(
                Intent(
                    Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                    Uri.parse("package:$packageName"),
                ),
            )
        } catch (_: ActivityNotFoundException) {
        }
    }

    private fun openBatteryOptimizationSettings() {
        val powerManager = getSystemService(PowerManager::class.java)
        val ignoring = powerManager?.isIgnoringBatteryOptimizations(packageName) == true
        val preferred = if (ignoring) {
            Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS)
        } else {
            Intent(
                Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS,
                Uri.parse("package:$packageName"),
            )
        }
        try {
            startActivity(preferred)
        } catch (e: ActivityNotFoundException) {
            try {
                startActivity(Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS))
            } catch (_: ActivityNotFoundException) {
                openAppDetailsSettings()
            }
        }
    }

    private fun openSettings() {
        startActivity(Intent(this, SettingsActivity::class.java))
    }

    private fun toastRes(resId: Int) {
        Toast.makeText(this, resId, Toast.LENGTH_SHORT).show()
    }
}
