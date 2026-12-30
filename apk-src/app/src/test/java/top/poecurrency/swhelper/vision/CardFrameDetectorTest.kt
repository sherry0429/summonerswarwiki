package top.poecurrency.swhelper.vision

import kotlin.math.abs
import kotlin.random.Random
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test

class CardFrameDetectorTest {
    private val detector = CardFrameDetector()

    @Test
    fun findsCardBorderAroundTap() {
        val pixels = screen(900, 1200) {
            card(left = 360, top = 500, size = 180, seed = 1)
        }
        val detection = detector.detect(
            pixels = pixels,
            width = 900,
            height = 1200,
            tapX = 450,
            tapY = 590,
            minSide = 40,
            maxSide = 320,
        )
        assertNotNull(detection)
        detection!!
        assertBoxNear(detection, expectedLeft = 360, expectedTop = 500, expectedSize = 180)
        assertTrue("score=${detection.score}", detection.score >= CardFrameDetector.Config.MIN_DETECTED_SCORE)
    }

    @Test
    fun picksTheCardContainingTheTapNotItsNeighbour() {
        val pixels = screen(1100, 1200) {
            card(left = 160, top = 500, size = 180, seed = 2)
            card(left = 400, top = 500, size = 180, seed = 3)
        }
        val detection = detector.detect(
            pixels = pixels,
            width = 1100,
            height = 1200,
            tapX = 500,
            tapY = 560,
            minSide = 40,
            maxSide = 320,
        )
        assertNotNull(detection)
        assertBoxNear(
            detection!!,
            expectedLeft = 400,
            expectedTop = 500,
            expectedSize = 180,
        )
    }

    @Test
    fun handlesTapNearCardCorner() {
        val pixels = screen(900, 1200) {
            card(left = 300, top = 400, size = 200, seed = 4)
        }
        val detection = detector.detect(
            pixels = pixels,
            width = 900,
            height = 1200,
            tapX = 310,
            tapY = 412,
            minSide = 40,
            maxSide = 340,
        )
        assertNotNull(detection)
        assertBoxNear(detection!!, expectedLeft = 300, expectedTop = 400, expectedSize = 200)
    }

    @Test
    fun doesNotScoreEmptyBackgroundAsCard() {
        val pixels = screen(900, 1200) {
            rectangle(0, 80, 900, 100, 0xFF242830.toInt())
            rectangle(0, 1100, 900, 1140, 0xFF242830.toInt())
        }
        val detection = detector.detect(
            pixels = pixels,
            width = 900,
            height = 1200,
            tapX = 450,
            tapY = 600,
            minSide = 40,
            maxSide = 320,
        )
        assertTrue(
            detection == null ||
                detection.score < CardFrameDetector.Config.MIN_DETECTED_SCORE,
        )
    }

    private fun assertBoxNear(
        detection: CardFrameDetector.Detection,
        expectedLeft: Int,
        expectedTop: Int,
        expectedSize: Int,
        tolerance: Int = 5,
    ) {
        assertEquals(expectedLeft.toFloat(), detection.left.toFloat(), tolerance.toFloat())
        assertEquals(expectedTop.toFloat(), detection.top.toFloat(), tolerance.toFloat())
        assertEquals(expectedSize.toFloat(), detection.width.toFloat(), tolerance.toFloat())
        assertEquals(expectedSize.toFloat(), detection.height.toFloat(), tolerance.toFloat())
    }

    private fun screen(width: Int, height: Int, block: ScreenScope.() -> Unit): IntArray {
        val pixels = IntArray(width * height) { BACKGROUND }
        val scope = ScreenScope(pixels, width, height)
        scope.block()
        return pixels
    }

    private inner class ScreenScope(
        val pixels: IntArray,
        val width: Int,
        val height: Int,
    ) {
        fun rectangle(left: Int, top: Int, right: Int, bottom: Int, color: Int) {
            for (y in top.coerceAtLeast(0) until bottom.coerceAtMost(height)) {
                for (x in left.coerceAtLeast(0) until right.coerceAtMost(width)) {
                    pixels[y * width + x] = color
                }
            }
        }

        fun card(left: Int, top: Int, size: Int, seed: Int) {
            val random = Random(seed)
            rectangle(left - 6, top - 6, left + size + 6, top + size + 6, 0xFF060606.toInt())
            rectangle(left, top, left + size, top + size, 0xFF2E2110.toInt())

            // Textured "artwork" interior made of blocky color tiles.
            val tile = 20
            var y = top
            while (y < top + size) {
                var x = left
                while (x < left + size) {
                    val color = (0x80 shl 24) or
                        (random.nextInt(90, 230) shl 16) or
                        (random.nextInt(70, 210) shl 8) or
                        random.nextInt(40, 190)
                    rectangle(x, y, x + tile, y + tile, color)
                    x += tile
                }
                y += tile
            }

            val border = 5
            val gold = 0xFFD9A441.toInt()
            rectangle(left, top, left + size, top + border, gold)
            rectangle(left, top + size - border, left + size, top + size, gold)
            rectangle(left, top, left + border, top + size, gold)
            rectangle(left + size - border, top, left + size, top + size, gold)

            // Star band and element badge, similar to the in-game card UI.
            for (i in 0 until 5) {
                val sx = left + 18 + i * 26
                rectangle(sx, top + 12, sx + 14, top + 26, 0xFFE83E8C.toInt())
            }
            rectangle(left + 10, top + size - 48, left + 34, top + size - 24, 0xFFFF4040.toInt())
        }
    }

    private companion object {
        const val BACKGROUND = 0xFF14161A.toInt()
    }
}
