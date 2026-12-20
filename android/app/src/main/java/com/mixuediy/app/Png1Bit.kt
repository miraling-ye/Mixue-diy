package com.mixuediy.app

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import java.io.ByteArrayOutputStream
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.security.MessageDigest
import java.util.zip.CRC32
import java.util.zip.Deflater

object Png1Bit {
    const val WIDTH = 900
    const val HEIGHT = 1230
    const val PPM = 7992 // 203 DPI

    private val PNG_MAGIC = byteArrayOf(0x89.toByte(), 'P'.code.toByte(), 'N'.code.toByte(), 'G'.code.toByte(), 0x0D, 0x0A, 0x1A, 0x0A)

    fun encodeFromPngBytes(inputPng: ByteArray): ByteArray {
        val bmp = BitmapFactory.decodeByteArray(inputPng, 0, inputPng.size)
            ?: throw IllegalArgumentException("图片解码失败")
        try {
            if (bmp.width != WIDTH || bmp.height != HEIGHT) {
                throw IllegalArgumentException("尺寸应为 ${WIDTH}x${HEIGHT}，实收 ${bmp.width}x${bmp.height}")
            }
            val pixels = IntArray(WIDTH * HEIGHT)
            bmp.getPixels(pixels, 0, WIDTH, 0, 0, WIDTH, HEIGHT)
            return pack1Bit(pixels, WIDTH, HEIGHT)
        } finally {
            bmp.recycle()
        }
    }

    private fun pack1Bit(argb: IntArray, w: Int, h: Int): ByteArray {
        val rowBytes = (w + 7) / 8
        val raw = ByteArray(h * (1 + rowBytes))
        for (y in 0 until h) {
            val rowOff = y * (1 + rowBytes)
            raw[rowOff] = 0 // filter type 0
            val base = y * w
            for (x in 0 until w) {
                val c = argb[base + x]
                val a = (c ushr 24) and 0xFF
                val r = (c ushr 16) and 0xFF
                val g = (c ushr 8) and 0xFF
                val b = c and 0xFF
                // Composite onto white then compute ITU-R 601-2 luminance
                val invA = 255 - a
                val rr = (r * a + 255 * invA) / 255
                val gg = (g * a + 255 * invA) / 255
                val bb = (b * a + 255 * invA) / 255
                val luma = rr * 0.299 + gg * 0.587 + bb * 0.114
                if (luma >= 128.0) {
                    val idx = rowOff + 1 + (x ushr 3)
                    raw[idx] = (raw[idx].toInt() or (1 shl (7 - (x and 7)))).toByte()
                }
            }
        }

        val deflater = Deflater(Deflater.BEST_COMPRESSION)
        deflater.setInput(raw)
        deflater.finish()
        val idatOut = ByteArrayOutputStream()
        val buf = ByteArray(16384)
        while (!deflater.finished()) {
            val n = deflater.deflate(buf)
            if (n > 0) idatOut.write(buf, 0, n)
        }
        deflater.end()

        val ihdr = ByteBuffer.allocate(13).order(ByteOrder.BIG_ENDIAN).apply {
            putInt(w)
            putInt(h)
            put(1) // bit depth = 1
            put(0) // color type = 0 (grayscale)
            put(0)
            put(0)
            put(0)
        }.array()

        val phys = ByteBuffer.allocate(9).order(ByteOrder.BIG_ENDIAN).apply {
            putInt(PPM)
            putInt(PPM)
            put(1) // unit = meter
        }.array()

        val out = ByteArrayOutputStream()
        out.write(PNG_MAGIC)
        out.write(makeChunk("IHDR", ihdr))
        out.write(makeChunk("pHYs", phys))
        out.write(makeChunk("IDAT", idatOut.toByteArray()))
        out.write(makeChunk("IEND", ByteArray(0)))
        return out.toByteArray()
    }

    private fun makeChunk(type: String, data: ByteArray): ByteArray {
        val typeBytes = type.toByteArray(Charsets.US_ASCII)
        val crc = CRC32().apply {
            update(typeBytes)
            update(data)
        }.value
        return ByteBuffer.allocate(12 + data.size).order(ByteOrder.BIG_ENDIAN).apply {
            putInt(data.size)
            put(typeBytes)
            put(data)
            putInt(crc.toInt())
        }.array()
    }

    fun checkFormat(data: ByteArray): Pair<Boolean, List<String>> {
        val notes = mutableListOf<String>()
        var ok = true
        fun fail(msg: String) { ok = false; notes.add("FAIL  $msg") }
        fun pass(msg: String) { notes.add("PASS  $msg") }

        if (data.size < 8 || !data.copyOfRange(0, 8).contentEquals(PNG_MAGIC)) {
            fail("不是 PNG")
            return false to notes
        }
        pass("PNG magic")

        val chunks = mutableMapOf<String, MutableList<ByteArray>>()
        var i = 8
        val bb = ByteBuffer.wrap(data).order(ByteOrder.BIG_ENDIAN)
        while (i + 12 <= data.size) {
            val ln = bb.getInt(i)
            val typ = String(data, i + 4, 4, Charsets.US_ASCII)
            if (ln < 0 || i + 12 + ln > data.size) {
                fail("PNG chunk 截断")
                return false to notes
            }
            chunks.getOrPut(typ) { mutableListOf() }.add(data.copyOfRange(i + 8, i + 8 + ln))
            i += 12 + ln
        }

        val ihdr = chunks["IHDR"]?.firstOrNull()
        if (ihdr == null || ihdr.size < 10) {
            fail("缺少 IHDR")
            return false to notes
        }
        val ib = ByteBuffer.wrap(ihdr).order(ByteOrder.BIG_ENDIAN)
        val w = ib.getInt(0)
        val h = ib.getInt(4)
        val depth = ihdr[8].toInt() and 0xFF
        val ctype = ihdr[9].toInt() and 0xFF

        if (w == WIDTH && h == HEIGHT) pass("尺寸 ${w}x${h}") else fail("尺寸 ${w}x${h} ≠ ${WIDTH}x${HEIGHT}")
        if (depth == 1) pass("bit depth 1") else fail("bit depth $depth ≠ 1")
        if (ctype == 0) pass("color type 0 (grayscale)") else fail("color type $ctype ≠ 0")

        val phys = chunks["pHYs"]?.firstOrNull()
        if (phys == null || phys.size < 9) {
            fail("缺少 pHYs")
        } else {
            val pb = ByteBuffer.wrap(phys).order(ByteOrder.BIG_ENDIAN)
            val xp = pb.getInt(0)
            val yp = pb.getInt(4)
            val unit = phys[8].toInt() and 0xFF
            if (xp == PPM && yp == PPM && unit == 1) pass("pHYs 7992/7992 (203 DPI)")
            else fail("pHYs $xp/$yp unit=$unit")
        }

        if (chunks.containsKey("tRNS")) fail("含 tRNS 透明块") else pass("无 tRNS 块")
        return ok to notes
    }

    fun sha256Hex(data: ByteArray): String {
        val digest = MessageDigest.getInstance("SHA-256").digest(data)
        return digest.joinToString("") { "%02x".format(it) }
    }
}
