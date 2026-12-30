package top.poecurrency.swhelper.vision

import android.graphics.Bitmap
import kotlin.math.ceil
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt

/**
 * Android-side adapter for [CardFrameDetector]. It crops a region of interest around the tap,
 * runs detection at a reduced resolution, maps the result back to full screenshot pixels and
 * supplies a centered fallback crop for retries when detection is unreliable.
 */
class CardFrameLocator(
    private val detector: CardFrameDetector = CardFrameDetector(),
) {
    fun locate(screenshot: Bitmap, tapX: Int, tapY: Int, density: Float): LocatedCards {
        val screenWidth = screenshot.width
        val screenHeight = screenshot.height
        val clampedTapX = tapX.coerceIn(0, screenWidth - 1)
        val clampedTapY = tapY.coerceIn(0, screenHeight - 1)
        val fallback = fallbackBox(clampedTapX, clampedTapY, screenWidth, screenHeight, density)

        val minScreenSide = min(screenWidth, screenHeight).toFloat()
        val maxCardSide = min(MAX_CARD_DP * density, minScreenSide * MAX_SCREEN_FRACTION)
        val half = ceil(maxCardSide).toInt() + 2
        val roiLeft = (clampedTapX - half).coerceAtLeast(0)
        val roiTop = (clampedTapY - half).coerceAtLeast(0)
        val roiRight = (clampedTapX + half).coerceAtMost(screenWidth)
        val roiBottom = (clampedTapY + half).coerceAtMost(screenHeight)
        val roiWidth = roiRight - roiLeft
        val roiHeight = roiBottom - roiTop
        if (roiWidth < 8 || roiHeight < 8) {
            return LocatedCards(primary = fallback, alternate = null)
        }

        var roiBitmap: Bitmap? = null
        var detectBitmap: Bitmap? = null
        try {
            val createdRoi = Bitmap.createBitmap(screenshot, roiLeft, roiTop, roiWidth, roiHeight)
            roiBitmap = createdRoi
            val factor = min(1f, DETECT_MAX_EDGE.toFloat() / max(roiWidth, roiHeight))
            val detectWidth = ceil(roiWidth * factor).toInt().coerceAtLeast(1)
            val detectHeight = ceil(roiHeight * factor).toInt().coerceAtLeast(1)
            val detect = if (detectWidth != roiWidth || detectHeight != roiHeight) {
                Bitmap.createScaledBitmap(createdRoi, detectWidth, detectHeight, true)
            } else {
                createdRoi
            }
            detectBitmap = detect

            val pixels = IntArray(detectWidth * detectHeight)
            detect.getPixels(pixels, 0, detectWidth, 0, 0, detectWidth, detectHeight)

            val localTapX = (((clampedTapX - roiLeft).toFloat() * detectWidth) / roiWidth).toInt()
                .coerceIn(0, detectWidth - 1)
            val localTapY = (((clampedTapY - roiTop).toFloat() * detectHeight) / roiHeight).toInt()
                .coerceIn(0, detectHeight - 1)
            val minSide = max(8, (MIN_CARD_DP * density * factor).roundToInt())
            val maxSide = min(
                (maxCardSide * factor).roundToInt(),
                min(detectWidth, detectHeight),
            )

            val detection = if (minSide <= maxSide) {
                detector.detect(
                    pixels = pixels,
                    width = detectWidth,
                    height = detectHeight,
                    tapX = localTapX,
                    tapY = localTapY,
                    minSide = minSide,
                    maxSide = maxSide,
                )
            } else {
                null
            }

            if (detection == null) {
                return LocatedCards(primary = fallback, alternate = null)
            }

            val scaleX = roiWidth.toFloat() / detectWidth
            val scaleY = roiHeight.toFloat() / detectHeight
            val margin = max(2, (2f * density).roundToInt())
            val mapped = CardBox(
                left = roiLeft + (detection.left * scaleX).roundToInt(),
                top = roiTop + (detection.top * scaleY).roundToInt(),
                width = (detection.width * scaleX).roundToInt().coerceAtLeast(1),
                height = (detection.height * scaleY).roundToInt().coerceAtLeast(1),
                score = detection.score,
                detected = true,
            ).expanded(margin, screenWidth, screenHeight)

            return when {
                detection.score >= CardFrameDetector.Config.MIN_DETECTED_SCORE -> {
                    LocatedCards(primary = mapped, alternate = fallback)
                }
                detection.score >= CardFrameDetector.Config.MIN_ALTERNATE_SCORE -> {
                    LocatedCards(primary = fallback, alternate = mapped)
                }
                else -> {
                    LocatedCards(primary = fallback, alternate = null)
                }
            }
        } catch (e: OutOfMemoryError) {
            return LocatedCards(primary = fallback, alternate = null)
        } finally {
            val detected = detectBitmap
            val roi = roiBitmap
            if (detected != null && detected !== roi && !detected.isRecycled) {
                detected.recycle()
            }
            if (roi != null && roi !== detected && !roi.isRecycled) {
                roi.recycle()
            }
        }
    }

    fun fallbackBox(
        tapX: Int,
        tapY: Int,
        screenWidth: Int,
        screenHeight: Int,
        density: Float,
    ): CardBox {
        val side = (min(screenWidth, screenHeight) * FALLBACK_SCREEN_FRACTION)
            .roundToInt()
            .coerceAtLeast((48f * density).roundToInt())
            .coerceAtMost(min(screenWidth, screenHeight))
        val left = (tapX - side / 2).coerceIn(0, (screenWidth - side).coerceAtLeast(0))
        val top = (tapY - side / 2).coerceIn(0, (screenHeight - side).coerceAtLeast(0))
        return CardBox(left = left, top = top, width = side, height = side, detected = false)
    }

    private companion object {
        const val MIN_CARD_DP = 40f
        const val MAX_CARD_DP = 360f
        const val MAX_SCREEN_FRACTION = 0.40f
        const val FALLBACK_SCREEN_FRACTION = 0.18f
        const val DETECT_MAX_EDGE = 480
    }
}
