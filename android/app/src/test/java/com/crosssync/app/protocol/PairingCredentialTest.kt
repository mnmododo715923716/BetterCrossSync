package com.crosssync.app.protocol

import org.junit.Assert.*
import org.junit.Test

class PairingCredentialTest {
    private val key = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
    private val fingerprint = "AB".repeat(32)
    private val device = "01234567-89ab-4cde-8fab-0123456789ab"

    @Test fun relayUsesBinaryKeyAndCanonicalCertificateFingerprint() {
        val login = PairingCredential.create(key.uppercase(), fingerprint, device)
        assertNull(login.pairingCode)
        assertEquals("9bf5eaf872f9645adc424a5526e898eced0cfd711f7853f8cf23ad104fe30f1b", login.relayToken)
        assertTrue(login.matches(fingerprint.lowercase()))
        val other = fingerprint.dropLast(1) + "0"
        assertFalse(login.matches(other))
        assertNotEquals(login.relayToken, PairingCredential.create(key, other, device).relayToken)
        assertNotEquals(login.relayToken, PairingCredential.create(key, fingerprint, device.reversed()).relayToken)
    }

    @Test fun legacyPairingIsAlsoPinnedAndPreservesLeadingZeroes() {
        val pairing = PairingCredential.create("012345", fingerprint, device)
        assertEquals("012345", pairing.pairingCode)
        assertNull(pairing.relayToken)
        assertFalse(pairing.matches("00".repeat(32)))
    }

    @Test fun invalidCredentialsAreRejectedWithoutTruncating() {
        for (input in listOf("", key + "a", key.dropLast(1), "0000000", "Z".repeat(64), "123456$key")) {
            assertThrows(IllegalArgumentException::class.java) { PairingCredential.create(input, fingerprint, device) }
        }
        assertThrows(IllegalArgumentException::class.java) {
            PairingCredential.create(key, fingerprint.take(32), device)
        }
    }

    @Test fun pastedSecretsAreExcludedFromAutomaticClipboardSync() {
        assertTrue(PairingCredential.looksLikeSecret(" $key\r\n"))
        assertTrue(PairingCredential.looksLikeSecret("# relay\nCROSSSYNC_LOGIN_KEY=$key\n"))
        assertFalse(PairingCredential.looksLikeSecret("ordinary text"))
    }
}
