package com.griffinwebnet.shtrail

// Writing JSON is forty lines. A serialisation library is a dependency.

internal class JsonObject {
    private val out = StringBuilder("{")

    fun field(name: String, value: Any?) {
        raw(name, buildString { appendValue(value) })
    }

    fun raw(name: String, json: String) {
        if (out.length > 1) out.append(',')
        out.appendString(name)
        out.append(':').append(json)
    }

    fun build(): String = out.append('}').toString()
}

internal inline fun json(block: JsonObject.() -> Unit): String = JsonObject().apply(block).build()

private fun StringBuilder.appendValue(value: Any?) {
    when (value) {
        null -> append("null")
        is Boolean -> append(value.toString())
        // NaN and Infinity are not JSON, and one of them would cost the batch.
        is Double -> if (value.isFinite()) append(value.toString()) else append("null")
        is Float -> if (value.isFinite()) append(value.toString()) else append("null")
        is Int, is Long, is Short, is Byte -> append(value.toString())
        is Map<*, *> -> {
            val obj = JsonObject()
            value.forEach { (k, v) -> obj.field(k.toString(), v) }
            append(obj.build())
        }
        else -> appendString(value.toString())
    }
}

private fun StringBuilder.appendString(s: String) {
    append('"')
    for (c in s) {
        when {
            c == '"' -> append("\\\"")
            c == '\\' -> append("\\\\")
            c == '\n' -> append("\\n")
            c == '\r' -> append("\\r")
            c == '\t' -> append("\\t")
            c < ' ' -> append("\\u").append(c.code.toString(16).padStart(4, '0'))
            else -> append(c)
        }
    }
    append('"')
}
