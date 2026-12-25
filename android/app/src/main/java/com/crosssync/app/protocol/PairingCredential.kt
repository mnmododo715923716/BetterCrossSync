package com.crosssync.app.protocol

import javax.crypto.Mac
import javax.crypto.spec.SecretKeySpec

/** A pending login is valid only for the exact certificate the user checked. */
class PairingCredential private constructor(
    private val fingerprint: String,
    val relayToken: String?,
    val pairingCode: String?,
) {
    fun matches(peerFingerprint: String) = fingerprint.equals(peerFingerprint, ignoreCase = true)

    companion object {
        private val HEX_KEY = Regex("[0-9A-Fa-f]{64}")
        private val LAN_CODE = Regex("[0-9]{6}")
        private val ENV_KEY = Regex("""(?m)^[ \t]*(?:export[ \t]+)?CROSSSYNC_LOGIN_KEY[ \t]*=""")

        fun isKey(input: String) = HEX_KEY.matches(input)
        fun isCode(input: String) = LAN_CODE.matches(input)

        // Copying a key to paste it in the login dialog must not put it into sync or history.
        fun looksLikeSecret(text: String) = isKey(text.trim()) || ENV_KEY.containsMatchIn(text)

        fun create(input: String, fingerprint: String, deviceId: String): PairingCredential {
            require(isKey(fingerprint))
            if (isCode(input)) return PairingCredential(fingerprint, null, input)
            require(isKey(input))
            val key = ByteArray(32) { index -> input.substring(2 * index, 2 * index + 2).toInt(16).toByte() }
            val mac = Mac.getInstance("HmacSHA256")
            try {
                mac.init(SecretKeySpec(key, "HmacSHA256"))
            } finally {
                key.fill(0)
            }
            val message = "CrossSync-v2:${fingerprint.lowercase()}:$deviceId"
            val token = mac.doFinal(message.toByteArray(Charsets.UTF_8)).joinToString("") { "%02x".format(it) }
            return PairingCredential(fingerprint, token, null)
        }
    }
}
