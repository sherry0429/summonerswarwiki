package top.poecurrency.swhelper.vision

import kotlin.math.abs
import kotlin.math.max
import kotlin.math.min

/**
 * Locates a square card frame around a tap point using edge continuity on the four sides.
 *
 * This is intentionally pure Kotlin (ARGB pixels in, rectangle out) so it can be tested on
 * the JVM and so the app does not need OpenCV for the first iteration. It runs on a
 * downscaled region of interest; the Android-side locator maps the result back to screen
 * pixels.
 */
class CardFrameDetector(
    private val config: Config = Config(),
) {
    data class Config(
        val edgeThreshold: Int = 120,
        val bandRadius: Int = 2,
        val coarseSideStep: Int = 4,
        val coarsePosStep: Int = 2,
        val fineRadius: Int = 6,
    ) {
        companion object {
            const val MIN_DETECTED_SCORE = 0.40f
            const val MIN_ALTERNATE_SCORE = 0.22f
        }
    }

    data class Detection(
        val left: Int,
        val top: Int,
        val width: Int,
        val height: Int,
        val score: Float,
    )

    /**
     * @param pixels ARGB pixels of an image of size [width] x [height].
     * @param minSide smallest side length to consider, in pixels of this image.
     * @param maxSide largest side length to consider, in pixels of this image.
     * @return the best square containing the tap, or null if no square fits.
     */
    fun detect(
        pixels: IntArray,
        width: Int,
        height: Int,
        tapX: Int,
        tapY: Int,
        minSide: Int,
        maxSide: Int,
    ): Detection? {
        if (width < 3 || height < 3 || pixels.size < width * height) return null
        if (tapX !in 0 until width || tapY !in 0 until height) return null

        val smallest = max(2, minSide)
        val largest = min(maxSide, min(width, height))
        if (smallest > largest) return null

        val edges = buildEdgeMap(pixels, width, height)
        val stride = width + 1
        val integral = buildIntegral(edges, width, height)

        var bestScore = -1f
        var bestX = 0
        var bestY = 0
        var bestSide = 0

        var side = smallest
        while (side <= largest) {
            val minX = max(0, tapX - side + 1)
            val maxX = min(tapX, width - side)
            val minY = max(0, tapY - side + 1)
            val maxY = min(tapY, height - side)
            if (minX <= maxX && minY <= maxY) {
                var y = minY
                while (y <= maxY) {
                    var x = minX
                    while (x <= maxX) {
                        val score = scoreSquare(
                            integral, stride, width, height, x, y, side, config.bandRadius,
                        )
                        if (score > bestScore) {
                            bestScore = score
                            bestX = x
                            bestY = y
                            bestSide = side
                        }
                        x += config.coarsePosStep
                    }
                    y += config.coarsePosStep
                }
            }
            side += config.coarseSideStep
        }

        if (bestScore < 0f) return null

        // Refine around the coarse winner at single-pixel resolution.
        val fineRad = config.fineRadius
        val fineSideFrom = max(smallest, bestSide - config.coarseSideStep - 1)
        val fineSideTo = min(largest, bestSide + config.coarseSideStep + 1)
        for (s in fineSideFrom..fineSideTo) {
            val minX = maxOf(0, tapX - s + 1, bestX - fineRad)
            val maxX = minOf(tapX, width - s, bestX + fineRad)
            val minY = maxOf(0, tapY - s + 1, bestY - fineRad)
            val maxY = minOf(tapY, height - s, bestY + fineRad)
            if (minX > maxX || minY > maxY) continue
            for (y in minY..maxY) {
                for (x in minX..maxX) {
                    val score = scoreSquare(
                        integral, stride, width, height, x, y, s, config.bandRadius,
                    )
                    if (score > bestScore) {
                        bestScore = score
                        bestX = x
                        bestY = y
                        bestSide = s
                    }
                }
            }
        }

        return Detection(
            left = bestX,
            top = bestY,
            width = bestSide,
            height = bestSide,
            score = bestScore,
        )
    }

    private fun buildEdgeMap(pixels: IntArray, width: Int, height: Int): ByteArray {
        val gray = IntArray(pixels.size)
        for (i in pixels.indices) {
            val p = pixels[i]
            val r = (p ushr 16) and 0xFF
            val g = (p ushr 8) and 0xFF
            val b = p and 0xFF
            gray[i] = (r * 299 + g * 587 + b * 114) / 1000
        }

        val raw = ByteArray(pixels.size)
        val stride = width
        for (y in 1 until height - 1) {
            val row = y * stride
            val prev = row - stride
            val next = row + stride
            for (x in 1 until width - 1) {
                val i = row + x
                val gx = (gray[prev + x + 1] + 2 * gray[row + x + 1] + gray[next + x + 1]) -
                    (gray[prev + x - 1] + 2 * gray[row + x - 1] + gray[next + x - 1])
                val gy = (gray[next + x - 1] + 2 * gray[next + x] + gray[next + x + 1]) -
                    (gray[prev + x - 1] + 2 * gray[prev + x] + gray[prev + x + 1])
                if (abs(gx) + abs(gy) >= config.edgeThreshold) {
                    raw[i] = 1
                }
            }
        }

        // Dilate by one pixel so a rectangle slightly off the strongest edge still scores.
        val dilated = ByteArray(pixels.size)
        for (y in 0 until height) {
            for (x in 0 until width) {
                if (raw[y * width + x].toInt() == 0) continue
                val y0 = max(0, y - 1)
                val y1 = min(height - 1, y + 1)
                val x0 = max(0, x - 1)
                val x1 = min(width - 1, x + 1)
                for (yy in y0..y1) {
                    for (xx in x0..x1) {
                        dilated[yy * width + xx] = 1
                    }
                }
            }
        }
        return dilated
    }

    private fun buildIntegral(edges: ByteArray, width: Int, height: Int): IntArray {
        val stride = width + 1
        val integral = IntArray(stride * (height + 1))
        for (y in 0 until height) {
            var rowSum = 0
            val srcRow = y * width
            val dstRow = (y + 1) * stride
            val prevRow = y * stride
            for (x in 0 until width) {
                rowSum += edges[srcRow + x].toInt()
                integral[dstRow + x + 1] = integral[prevRow + x + 1] + rowSum
            }
        }
        return integral
    }

    private fun scoreSquare(
        integral: IntArray,
        stride: Int,
        width: Int,
        height: Int,
        x: Int,
        y: Int,
        side: Int,
        band: Int,
    ): Float {
        val inset = side / 10
        val xl = x + inset
        val xr = x + side - inset
        val yt = y + inset
        val yb = y + side - inset
        if (xr <= xl || yb <= yt) return 0f

        val top = density(integral, stride, width, height, xl, y - band, xr, y + band + 1)
        val bottom = density(
            integral, stride, width, height, xl, y + side - 1 - band, xr, y + side + band,
        )
        val left = density(integral, stride, width, height, x - band, yt, x + band + 1, yb)
        val right = density(
            integral, stride, width, height, x + side - 1 - band, yt, x + side + band, yb,
        )

        val weakest = min(min(top, bottom), min(left, right))
        val average = (top + bottom + left + right) / 4f
        return average * (0.4f + 0.6f * weakest)
    }

    private fun density(
        integral: IntArray,
        stride: Int,
        width: Int,
        height: Int,
        left: Int,
        top: Int,
        right: Int,
        bottom: Int,
    ): Float {
        val l = left.coerceIn(0, width)
        val t = top.coerceIn(0, height)
        val r = right.coerceIn(0, width)
        val b = bottom.coerceIn(0, height)
        if (r <= l || b <= t) return 0f
        val sum = integral[b * stride + r] - integral[t * stride + r] -
            integral[b * stride + l] + integral[t * stride + l]
        return sum.toFloat() / ((r - l) * (b - t)).toFloat()
    }
}
