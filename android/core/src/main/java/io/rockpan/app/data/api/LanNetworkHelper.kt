package io.rockpan.app.data.api

import java.net.Inet4Address
import java.net.NetworkInterface

/**
 * 校验字符串是否为 RFC1918 私网或 Tailscale CGNAT (100.64.0.0/10) IPv4 地址。
 */
fun isPrivateLanIpv4(host: String): Boolean {
    val parts = host.trim().split('.')
    if (parts.size != 4) return false
    val octets = parts.map { it.toIntOrNull() ?: return false }
    if (octets.any { it !in 0..255 }) return false
    val a = octets[0]
    val b = octets[1]
    return a == 10 ||
        (a == 172 && b in 16..31) ||
        (a == 192 && b == 168) ||
        (a == 100 && b in 64..127)
}

/**
 * 枚举本机可用的私网 / Tailscale IPv4 网卡地址（避开 Android 11+ Go net.Interfaces() netlink 限制）。
 */
fun discoverPrivateLanIpv4s(maxCount: Int = 3): List<String> {
    if (maxCount <= 0) return emptyList()
    return runCatching {
        val out = linkedSetOf<String>()
        val ifaces = NetworkInterface.getNetworkInterfaces() ?: return emptyList()
        for (iface in ifaces.toList()) {
            if (!iface.isUp || iface.isLoopback || iface.isVirtual) continue
            for (addr in iface.inetAddresses.toList()) {
                if (addr is Inet4Address && !addr.isLoopbackAddress) {
                    val host = addr.hostAddress.orEmpty()
                    if (isPrivateLanIpv4(host)) {
                        out.add(host)
                        if (out.size >= maxCount) return out.toList()
                    }
                }
            }
        }
        out.toList()
    }.getOrDefault(emptyList())
}

/**
 * 判断用户输入文本是否为合法的局域网 IP:端口 地址（含可选 http:// 前缀）。
 */
fun isPrivateLanEndpointFormat(raw: String): Boolean {
    val clean = raw.trim()
        .removePrefix("http://")
        .removePrefix("https://")
        .trimEnd('/')
    val colon = clean.lastIndexOf(':')
    if (colon <= 0 || colon >= clean.length - 1) return false
    val host = clean.substring(0, colon)
    val port = clean.substring(colon + 1).toIntOrNull() ?: return false
    return port in 1..65535 && isPrivateLanIpv4(host)
}
