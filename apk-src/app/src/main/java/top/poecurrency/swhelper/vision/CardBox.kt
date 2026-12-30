package top.poecurrency.swhelper.vision

/**
 * A square-ish bounding box in screen/screenshot pixels. Right and bottom are exclusive.
 */
data class CardBox(
    val left: Int,
    val top: Int,
    val width: Int,
    val height: Int,
    val score: Float = 0f,
    val detected: Boolean = false,
) {
    val right: Int get() = left + width
    val bottom: Int get() = top + height
    val centerX: Float get() = left + width / 2f
    val centerY: Float get() = top + height / 2f

    fun contains(x: Int, y: Int): Boolean {
        return x >= left && x < right && y >= top && y < bottom
    }

    fun expanded(margin: Int, maxWidth: Int, maxHeight: Int): CardBox {
        if (margin <= 0) return clamp(maxWidth, maxHeight)
        val newLeft = (left - margin).coerceAtLeast(0)
        val newTop = (top - margin).coerceAtLeast(0)
        val newRight = (right + margin).coerceAtMost(maxWidth)
        val newBottom = (bottom + margin).coerceAtMost(maxHeight)
        return copy(
            left = newLeft,
            top = newTop,
            width = (newRight - newLeft).coerceAtLeast(1),
            height = (newBottom - newTop).coerceAtLeast(1),
        )
    }

    fun clamp(maxWidth: Int, maxHeight: Int): CardBox {
        val clampedWidth = width.coerceIn(1, maxWidth.coerceAtLeast(1))
        val clampedHeight = height.coerceIn(1, maxHeight.coerceAtLeast(1))
        val clampedLeft = left.coerceIn(0, (maxWidth - clampedWidth).coerceAtLeast(0))
        val clampedTop = top.coerceIn(0, (maxHeight - clampedHeight).coerceAtLeast(0))
        return copy(left = clampedLeft, top = clampedTop, width = clampedWidth, height = clampedHeight)
    }
}

data class LocatedCards(
    val primary: CardBox,
    val alternate: CardBox?,
)
