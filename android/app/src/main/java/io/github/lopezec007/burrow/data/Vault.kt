// Where the account is kept: one small file in the app's private storage,
// encrypted with a key that never leaves the phone's keystore (KeystoreBox),
// so that the tokens are of no use in a copy of the file.
package io.github.lopezec007.burrow.data

import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import kotlinx.serialization.json.Json
import java.io.File
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/** Encrypts and decrypts the vault's file. */
interface SecretBox {
    fun seal(plain: ByteArray): ByteArray
    fun open(sealed: ByteArray): ByteArray
}

/**
 * AES-256-GCM under a key made in, and never readable outside, the Android
 * keystore. No user authentication is asked for: the apps Burrow serves
 * sync in the background, with the screen off.
 */
class KeystoreBox(private val alias: String = "burrow.vault.1") : SecretBox {
    private fun key(): SecretKey {
        val ks = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        (ks.getKey(alias, null) as? SecretKey)?.let { return it }
        val gen = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore")
        gen.init(
            KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256)
                .build(),
        )
        return gen.generateKey()
    }

    override fun seal(plain: ByteArray): ByteArray {
        val c = Cipher.getInstance(TRANSFORM)
        c.init(Cipher.ENCRYPT_MODE, key())
        val iv = c.iv
        return byteArrayOf(iv.size.toByte()) + iv + c.doFinal(plain)
    }

    override fun open(sealed: ByteArray): ByteArray {
        val n = sealed[0].toInt()
        val c = Cipher.getInstance(TRANSFORM)
        c.init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(128, sealed, 1, n))
        return c.doFinal(sealed, 1 + n, sealed.size - 1 - n)
    }

    private companion object {
        const val TRANSFORM = "AES/GCM/NoPadding"
    }
}

class Vault(private val file: File, private val box: SecretBox) {
    private val json = Json { ignoreUnknownKeys = true }

    /**
     * What was saved, or an empty state when there is nothing or it cannot
     * be read (the keystore's key is gone, as after a restore onto another
     * phone): the user signs in again.
     */
    fun load(): State = try {
        if (file.exists()) json.decodeFromString(State.serializer(), box.open(file.readBytes()).decodeToString()) else State()
    } catch (_: Exception) {
        State()
    }

    /** Written beside the file and then renamed over it: a crash leaves the old one or the new one. */
    fun save(state: State) {
        val tmp = File(file.parentFile, file.name + ".new")
        tmp.writeBytes(box.seal(json.encodeToString(State.serializer(), state).encodeToByteArray()))
        if (!tmp.renameTo(file)) {
            file.delete()
            check(tmp.renameTo(file)) { "could not save the account" }
        }
    }
}
