package com.teatt.pocket.data.chat

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull

/** Only the gateway's explicitly public, bounded summary. Never parse markup or provider output. */
@Serializable
data class PublicThinking(
    val text: String,
    val durationMs: Long = 0,
    val truncated: Boolean = false,
    val status: String = "completed"
) {
    companion object {
        const val LIMIT = 8192 // Unicode code points, same limit as the server
        const val MAX_MS = 24L * 60L * 60L * 1000L

        fun bounded(value: String, limit: Int = LIMIT): String =
            if (value.length <= limit) value else {
                val tested = minOf(value.length, limit * 2)
                if (value.codePointCount(0, tested) <= limit && tested == value.length) value
                else value.substring(0, value.offsetByCodePoints(0, limit))
            }

        fun parse(j: JsonObject, live: Boolean = false): PublicThinking? {
            val raw = (j["text"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull ?: return null
            val text = bounded(raw)
            if (text.isBlank()) return null
            val status = when (j.str("status")) {
                "streaming" -> if (live) "streaming" else "completed"
                "interrupted" -> "interrupted"
                "completed", "" -> "completed"
                else -> return null
            }
            return PublicThinking(text, j.long("durationMs").coerceIn(0, MAX_MS), raw.length > text.length || j.yes("truncated"), status)
        }
    }
}
