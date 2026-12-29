package com.teatt.pocket.feature.eat

import com.teatt.pocket.data.*
import java.math.BigDecimal
import java.math.RoundingMode
import kotlin.random.Random

internal fun units(value: String): Long? {
    if (!Regex("""(?:\d{1,5}(?:\.\d{0,2})?|\.\d{1,2})""").matches(value.trim())) return null
    return value.trim().toBigDecimalOrNull()?.movePointRight(2)?.longValueExact()?.takeIf { it in 0..1000000 }
}
internal fun weightString(value: Double) = BigDecimal.valueOf(value).stripTrailingZeros().toPlainString()
internal fun shareText(unit: Long, total: Long): String {
    if (total <= 0L) return "—"
    if (unit == 0L) return "0%"
    if (unit == total) return "100%"
    if (unit * 10000 < total) return "<0.01%"
    if ((total-unit) * 10000 < total) return ">99.99%"
    val pct = BigDecimal.valueOf(unit * 100).divide(BigDecimal.valueOf(total), 2, RoundingMode.HALF_UP)
    return if (pct.signum() == 0) "<0.01%" else pct.stripTrailingZeros().toPlainString() + "%"
}
internal data class Wedge(val name: String, val weight: Long, val dishId: Int? = null, val store: String = "")
internal data class Slice(val wedge: Wedge, val lo: Long, val hi: Long, val total: Long) {
    val start: Double get() = 360.0 * lo / total
    val end: Double get() = 360.0 * hi / total
    val landing: Double get() = (360.0 - (start + end) / 2) % 360.0
}
internal fun wedges(w: EatWheel, dishes: List<EatDish>, group: String = ""): List<Wedge> = buildList {
    if (w.kind == "food" && w.autoDishes) {
        val excluded = w.excludedDishIds.toHashSet()
        dishes.filter { it.id !in excluded }.forEach { add(Wedge(it.name,100,it.id,it.storeName)) }
    }
    for (i in w.items) if (w.kind != "drink" || group.isEmpty() || i.group == group)
        add(Wedge(i.name, if (w.kind == "custom") units(weightString(i.weight)) ?: 0L else 100L))
}
internal fun slices(items: List<Wedge>): List<Slice> {
    val total = items.sumOf { it.weight }; var end = 0L
    return items.filter { it.weight > 0 }.map { Slice(it, end, (end + it.weight).also { v -> end = v }, total) }
}
internal fun draw(pool: List<Slice>, ticket: Long): Slice = pool.first { ticket in it.lo until it.hi }
internal fun pick(pool: List<Slice>, avoid: Wedge? = null, rng: Random = Random.Default): Slice {
    val eligible = if (pool.size > 1 && avoid != null) pool.filter { it.wedge != avoid } else pool
    var t = rng.nextLong(eligible.sumOf { it.wedge.weight })
    return eligible.first { if (t < it.wedge.weight) true else { t -= it.wedge.weight; false } }
}
