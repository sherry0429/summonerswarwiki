package top.poecurrency.swhelper.util

import android.content.Context
import android.hardware.display.DisplayManager
import android.util.DisplayMetrics
import android.view.Display

object DisplayGeometry {
    data class ScreenSize(val width: Int, val height: Int)

    fun realSize(context: Context): ScreenSize {
        val displayManager = context.getSystemService(DisplayManager::class.java)
        val display = displayManager?.getDisplay(Display.DEFAULT_DISPLAY)
        if (display != null) {
            val metrics = DisplayMetrics()
            @Suppress("DEPRECATION")
            display.getRealMetrics(metrics)
            if (metrics.widthPixels > 0 && metrics.heightPixels > 0) {
                return ScreenSize(metrics.widthPixels, metrics.heightPixels)
            }
        }
        val metrics = context.resources.displayMetrics
        return ScreenSize(metrics.widthPixels, metrics.heightPixels)
    }

    fun density(context: Context): Float = context.resources.displayMetrics.density

    fun statusBarHeight(context: Context): Int {
        return dimension(context, "status_bar_height", fallbackDp = 24f)
    }

    fun navigationBarHeight(context: Context): Int {
        return dimension(context, "navigation_bar_height", fallbackDp = 0f)
    }

    private fun dimension(context: Context, name: String, fallbackDp: Float): Int {
        val resources = context.resources
        val id = resources.getIdentifier(name, "dimen", "android")
        return if (id > 0) {
            resources.getDimensionPixelSize(id)
        } else {
            (fallbackDp * resources.displayMetrics.density).toInt()
        }
    }
}
