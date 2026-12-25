package com.crosssync.app.data.repository

import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import java.security.KeyStore
import java.util.Base64
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/** The Android Keystore key never leaves the device. Bind each value to its certificate. */
internal object PairingStore {
    private const val KEYSTORE = "AndroidKeyStore"
    private const val ALIAS = "crosssync.pairing.v1"
    private const val PREFIX = "sealed-v1."
    private const val CIPHER = "AES/GCM/NoPadding"
    private const val IV_BYTES = 12

    @Synchronized
    private fun key(): SecretKey {
        val store = KeyStore.getInstance(KEYSTORE).apply { load(null) }
        (store.getKey(ALIAS, null) as? SecretKey)?.let { return it }
        val spec = KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
            .setKeySize(256)
            .build()
        return KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, KEYSTORE).run {
            init(spec)
            generateKey()
        }
    }

    fun seal(fingerprint: String, token: String): String {
        val cipher = Cipher.getInstance(CIPHER)
        cipher.init(Cipher.ENCRYPT_MODE, key())
        cipher.updateAAD(fingerprint.toByteArray())
        check(cipher.iv.size == IV_BYTES)
        return PREFIX + Base64.getEncoder().encodeToString(cipher.iv + cipher.doFinal(token.toByteArray()))
    }

    fun open(fingerprint: String, encoded: String): String {
        // Older versions saved LAN pairings as a plain token in the private app preferences.
        if (!encoded.startsWith(PREFIX)) return encoded
        val bytes = Base64.getDecoder().decode(encoded.removePrefix(PREFIX))
        val cipher = Cipher.getInstance(CIPHER)
        cipher.init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(128, bytes, 0, IV_BYTES))
        cipher.updateAAD(fingerprint.toByteArray())
        return String(cipher.doFinal(bytes, IV_BYTES, bytes.size - IV_BYTES), Charsets.UTF_8)
    }
}
