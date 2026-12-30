package top.poecurrency.swhelper.capture

import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.PixelFormat
import android.hardware.display.DisplayManager
import android.hardware.display.VirtualDisplay
import android.media.Image
import android.media.ImageReader
import android.media.projection.MediaProjection
import android.media.projection.MediaProjectionManager
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.util.DisplayMetrics
import android.util.Log
import android.view.Display

/**
 * Owns one MediaProjection session: virtual display, image reader, one-frame capture and
 * display-size changes. All MediaProjection APIs are confined to [mainHandler] except the
 * frame grab itself, which is lock-protected. A frame grab should only happen while the app
 * hides its own overlays and after a short settle delay.
 */
class ScreenCaptureController(
    private val context: Context,
    private val onProjectionStopped: () -> Unit,
    private val onDisplayChanged: () -> Unit,
) {
    private val mainHandler = Handler(Looper.getMainLooper())
    private val displayManager = context.getSystemService(DisplayManager::class.java)
    private val projectionManager = context.getSystemService(MediaProjectionManager::class.java)
    private val lock = Any()

    private var projection: MediaProjection? = null
    private var virtualDisplay: VirtualDisplay? = null
    private var imageReader: ImageReader? = null
    private var displayListener: DisplayManager.DisplayListener? = null
    private var captureWidth = 0
    private var captureHeight = 0

    @Volatile
    private var stopped = true

    private val projectionCallback = object : MediaProjection.Callback() {
        override fun onStop() {
            handleProjectionStoppedBySystem()
        }

        // Added in Android 14. Registered before createVirtualDisplay as required by the platform.
        override fun onCapturedContentResize(width: Int, height: Int) {
            mainHandler.post {
                resizeCaptureIfNeeded(width, height, notifyDisplayChange = true)
            }
        }
    }

    fun isActive(): Boolean = !stopped && synchronized(lock) { imageReader != null }

    fun start(resultCode: Int, data: Intent): Boolean {
        stop()

        val newProjection = try {
            projectionManager.getMediaProjection(resultCode, data)
        } catch (e: Exception) {
            null
        } ?: return false

        synchronized(lock) {
            stopped = false
            projection = newProjection
            newProjection.registerCallback(projectionCallback, mainHandler)

            val listener = object : DisplayManager.DisplayListener {
                override fun onDisplayAdded(displayId: Int) = Unit
                override fun onDisplayRemoved(displayId: Int) = Unit

                override fun onDisplayChanged(displayId: Int) {
                    if (displayId == Display.DEFAULT_DISPLAY) {
                        mainHandler.post {
                            resizeCaptureIfNeeded(notifyDisplayChange = true)
                        }
                    }
                }
            }
            displayListener = listener
            displayManager.registerDisplayListener(listener, mainHandler)

            val ok = createCaptureLocked(newProjection)
            if (!ok) {
                cleanupLocked()
                projection = null
                newProjection.unregisterCallback(projectionCallback)
                try {
                    newProjection.stop()
                } catch (_: Exception) {
                }
                return false
            }
            return true
        }
    }

    /**
     * Waits up to [timeoutMs] for the newest frame and returns it as an ARGB_8888 bitmap.
     * The caller owns the returned bitmap.
     */
    fun captureLatest(timeoutMs: Long = 800L): Bitmap? {
        val deadline = SystemClock.uptimeMillis() + timeoutMs
        while (SystemClock.uptimeMillis() < deadline) {
            val bitmap = synchronized(lock) {
                if (stopped) return null
                val reader = imageReader ?: return null
                val image = try {
                    reader.acquireLatestImage()
                } catch (e: IllegalStateException) {
                    null
                }
                if (image != null) {
                    try {
                        imageToBitmap(image)
                    } catch (e: Exception) {
                        null
                    } finally {
                        image.close()
                    }
                } else {
                    null
                }
            }
            if (bitmap != null) return bitmap
            try {
                Thread.sleep(16L)
            } catch (e: InterruptedException) {
                Thread.currentThread().interrupt()
                return null
            }
        }
        return null
    }

    fun stop() {
        val oldProjection: MediaProjection?
        synchronized(lock) {
            if (stopped && projection == null) return
            stopped = true
            cleanupLocked()
            oldProjection = projection
            projection = null
        }
        if (oldProjection != null) {
            try {
                oldProjection.unregisterCallback(projectionCallback)
            } catch (_: Exception) {
            }
            try {
                oldProjection.stop()
            } catch (_: Exception) {
            }
        }
    }

    private fun handleProjectionStoppedBySystem() {
        var wasActive = false
        synchronized(lock) {
            if (stopped) return
            stopped = true
            wasActive = true
            cleanupLocked()
            projection = null
        }
        if (wasActive) {
            onProjectionStopped()
        }
    }

    private fun cleanupLocked() {
        releaseCaptureLocked()
        val listener = displayListener
        displayListener = null
        if (listener != null) {
            try {
                displayManager.unregisterDisplayListener(listener)
            } catch (_: Exception) {
            }
        }
    }

    private fun releaseCaptureLocked() {
        val display = virtualDisplay
        virtualDisplay = null
        try {
            display?.release()
        } catch (_: Exception) {
        }
        val reader = imageReader
        imageReader = null
        try {
            reader?.close()
        } catch (_: Exception) {
        }
        captureWidth = 0
        captureHeight = 0
    }

    /**
     * Resizes the existing virtual display and swaps in a new ImageReader. Do NOT create a new
     * virtual display here: with targetSdk 34+ a MediaProjection consent token can only back one
     * recording. Creating a second virtual display after a rotation makes the system invalidate
     * the session ("Reusing token") and stop the projection.
     */
    private fun resizeCaptureIfNeeded(
        requestedWidth: Int? = null,
        requestedHeight: Int? = null,
        notifyDisplayChange: Boolean = false,
    ): Boolean {
        val (realWidth, realHeight, densityDpi) = currentDisplayMetrics()
        val width = requestedWidth?.takeIf { it > 0 } ?: realWidth
        val height = requestedHeight?.takeIf { it > 0 } ?: realHeight
        if (width <= 0 || height <= 0) return false

        synchronized(lock) {
            if (stopped) return false
            if (width == captureWidth && height == captureHeight && imageReader != null) {
                return false
            }
            val display = virtualDisplay ?: return false
            val newReader = try {
                ImageReader.newInstance(width, height, PixelFormat.RGBA_8888, 2)
            } catch (e: Exception) {
                return false
            }
            try {
                display.resize(width, height, densityDpi)
                display.setSurface(newReader.surface)
            } catch (e: Exception) {
                try {
                    newReader.close()
                } catch (_: Exception) {
                }
                return false
            }
            val oldReader = imageReader
            imageReader = newReader
            captureWidth = width
            captureHeight = height
            try {
                oldReader?.close()
            } catch (_: Exception) {
            }
            if (notifyDisplayChange) {
                onDisplayChanged()
            }
            Log.d(TAG, "resized capture to ${width}x$height")
            return true
        }
    }

    private fun createCaptureLocked(mp: MediaProjection): Boolean {
        val (width, height, densityDpi) = currentDisplayMetrics()
        if (width <= 0 || height <= 0) return false

        // Release the old surface before creating a new one; recreate on rotations.
        releaseCaptureLocked()

        val reader = try {
            ImageReader.newInstance(width, height, PixelFormat.RGBA_8888, 2)
        } catch (e: Exception) {
            return false
        }

        val display = try {
            mp.createVirtualDisplay(
                "swhelper-capture",
                width,
                height,
                densityDpi,
                DisplayManager.VIRTUAL_DISPLAY_FLAG_AUTO_MIRROR,
                reader.surface,
                null,
                mainHandler,
            )
        } catch (e: Exception) {
            null
        }

        if (display == null) {
            try {
                reader.close()
            } catch (_: Exception) {
            }
            return false
        }

        imageReader = reader
        virtualDisplay = display
        captureWidth = width
        captureHeight = height
        return true
    }

    @Suppress("DEPRECATION")
    private fun currentDisplayMetrics(): Triple<Int, Int, Int> {
        val display = displayManager.getDisplay(Display.DEFAULT_DISPLAY)
            ?: return Triple(0, 0, 0)
        val metrics = DisplayMetrics()
        display.getRealMetrics(metrics)
        return Triple(metrics.widthPixels, metrics.heightPixels, metrics.densityDpi)
    }

    private fun imageToBitmap(image: Image): Bitmap? {
        if (image.planes.isEmpty()) return null
        val plane = image.planes[0]
        val pixelStride = plane.pixelStride
        val rowStride = plane.rowStride
        if (pixelStride <= 0 || rowStride <= 0) return null

        val width = image.width
        val height = image.height
        val paddingBytes = rowStride - pixelStride * width
        if (paddingBytes < 0) return null
        val paddedWidth = width + paddingBytes / pixelStride

        val padded = Bitmap.createBitmap(paddedWidth, height, Bitmap.Config.ARGB_8888)
        val buffer = plane.buffer
        buffer.rewind()
        padded.copyPixelsFromBuffer(buffer)

        if (paddedWidth == width) return padded

        val cropped = Bitmap.createBitmap(padded, 0, 0, width, height)
        padded.recycle()
        return cropped
    }

    private companion object {
        const val TAG = "SwHelperCapture"
    }
}
