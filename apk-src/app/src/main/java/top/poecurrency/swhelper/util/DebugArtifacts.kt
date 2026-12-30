package top.poecurrency.swhelper.util

import android.content.Context
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.PathEffect
import android.graphics.DashPathEffect
import android.util.Log
import java.io.File
import java.io.FileOutputStream
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import top.poecurrency.swhelper.vision.CardBox
import top.poecurrency.swhelper.vision.LocatedCards

/**
 * Debug-only helper: writes an annotated copy of the captured screen (tap point, detected box
 * and fallback box) into the app's external files dir so border detection can be tuned on a
 * real device without ADB screenshots.
 */
object DebugArtifacts {
    private const val TAG = "SwHelperDebug"

    fun saveCase(
        context: Context,
        screenshot: Bitmap,
        tapX: Int,
        tapY: Int,
        located: LocatedCards,
    ) {
        val baseDir = context.getExternalFilesDir("debug") ?: File(context.cacheDir, "debug")
        if (!baseDir.exists() && !baseDir.mkdirs()) return

        val density = context.resources.displayMetrics.density
        val annotated = screenshot.copy(Bitmap.Config.ARGB_8888, true) ?: return
        try {
            val canvas = Canvas(annotated)
            drawBox(canvas, located.primary, Color.parseColor("#FFFF8A00"), density, dashed = false)
            located.alternate?.let {
                drawBox(canvas, it, Color.parseColor("#FFB8B8B8"), density, dashed = true)
            }

            val tapPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
                color = Color.WHITE
                style = Paint.Style.STROKE
                strokeWidth = 3f * density
            }
            canvas.drawCircle(tapX.toFloat(), tapY.toFloat(), 9f * density, tapPaint)
            canvas.drawLine(
                tapX - 14f * density, tapY.toFloat(),
                tapX + 14f * density, tapY.toFloat(),
                tapPaint,
            )
            canvas.drawLine(
                tapX.toFloat(), tapY - 14f * density,
                tapX.toFloat(), tapY + 14f * density,
                tapPaint,
            )

            val stamp = SimpleDateFormat("yyyyMMdd-HHmmss-SSS", Locale.US).format(Date())
            val file = File(baseDir, "case-$stamp.jpg")
            FileOutputStream(file).use { out ->
                annotated.compress(Bitmap.CompressFormat.JPEG, 90, out)
            }
            Log.i(TAG, "saved ${file.absolutePath}")
        } finally {
            annotated.recycle()
        }
    }

    private fun drawBox(
        canvas: Canvas,
        box: CardBox,
        color: Int,
        density: Float,
        dashed: Boolean,
    ) {
        val paint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            this.color = color
            style = Paint.Style.STROKE
            strokeWidth = 3f * density
            if (dashed) {
                pathEffect = DashPathEffect(floatArrayOf(14f * density, 8f * density), 0f)
            }
        }
        canvas.drawRect(
            box.left.toFloat(),
            box.top.toFloat(),
            box.right.toFloat(),
            box.bottom.toFloat(),
            paint,
        )
    }
}
