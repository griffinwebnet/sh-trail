package com.griffinwebnet.shtrail

import com.sun.net.httpserver.HttpsConfigurator
import com.sun.net.httpserver.HttpsServer
import java.io.File
import java.net.InetSocketAddress
import java.net.Socket
import java.security.KeyStore
import java.security.cert.Certificate
import java.security.cert.CertificateException
import java.security.cert.X509Certificate
import java.util.concurrent.ArrayBlockingQueue
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import javax.net.ssl.KeyManagerFactory
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLEngine
import javax.net.ssl.TrustManagerFactory
import javax.net.ssl.X509ExtendedTrustManager
import kotlin.io.path.createTempDirectory
import kotlin.test.AfterTest
import kotlin.test.Test
import kotlin.test.assertContains
import kotlin.test.assertEquals
import kotlin.test.assertNotNull
import kotlin.test.assertNull

/** A server with a certificate it signed itself, as on a site with no CA of its own. */
class SslContextTest {
    private val dir = createTempDirectory("sh-trail").toFile()
    private val received = LinkedBlockingQueue<String>()
    private val servers = mutableListOf<HttpsServer>()

    @AfterTest
    fun stop() {
        Trail.init { captureCrashes = false }
        servers.forEach { it.stop(0) }
        dir.deleteRecursively()
    }

    private fun selfSigned(name: String, host: String): KeyStore {
        val file = File(dir, "$name.p12")
        val exit = ProcessBuilder(
            System.getProperty("java.home") + "/bin/keytool", "-genkeypair", "-alias", name, "-keyalg", "EC",
            "-dname", "CN=$name", "-ext", "SAN=$host", "-storetype", "PKCS12", "-storepass", "changeit",
            "-keystore", file.path,
        ).redirectErrorStream(true).redirectOutput(ProcessBuilder.Redirect.DISCARD).start().waitFor()
        assertEquals(0, exit)
        return KeyStore.getInstance("PKCS12").apply { file.inputStream().use { load(it, "changeit".toCharArray()) } }
    }

    private fun serve(store: KeyStore): String {
        val keys = KeyManagerFactory.getInstance(KeyManagerFactory.getDefaultAlgorithm()).apply { init(store, "changeit".toCharArray()) }
        val context = SSLContext.getInstance("TLS").apply { init(keys.keyManagers, null, null) }
        val server = HttpsServer.create(InetSocketAddress("127.0.0.1", 0), 0).apply {
            httpsConfigurator = HttpsConfigurator(context)
            createContext("/events") { exchange ->
                received += exchange.requestBody.reader().readText()
                exchange.sendResponseHeaders(204, -1)
                exchange.close()
            }
            start()
        }
        servers += server
        return "https://127.0.0.1:${server.address.port}/events"
    }

    private fun trusting(store: KeyStore): SSLContext {
        val certificates = KeyStore.getInstance(KeyStore.getDefaultType()).apply {
            load(null)
            setCertificateEntry("expected", store.getCertificate(store.aliases().nextElement()))
        }
        val trust = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm()).apply { init(certificates) }
        return SSLContext.getInstance("TLS").apply { init(null, trust.trustManagers, null) }
    }

    private fun post(url: String, tls: SSLContext?): Boolean {
        val result = ArrayBlockingQueue<Boolean>(1)
        JvmPlatform().post(url, "{}", { emptyMap() }, tls) { result += it }
        return assertNotNull(result.poll(10, TimeUnit.SECONDS))
    }

    @Test
    fun theSystemCheckRefusesASelfSignedServer() {
        assertEquals(false, post(serve(selfSigned("recorder", "ip:127.0.0.1")), null))
        assertNull(received.poll())
    }

    @Test
    fun theAppsOwnCheckAcceptsTheCertificateItExpects() {
        val recorder = selfSigned("recorder", "ip:127.0.0.1")
        assertEquals(true, post(serve(recorder), trusting(recorder)))
    }

    @Test
    fun anyOtherCertificateIsStillRefused() {
        val impostor = serve(selfSigned("impostor", "ip:127.0.0.1"))
        assertEquals(false, post(impostor, trusting(selfSigned("recorder", "ip:127.0.0.1"))))
        assertNull(received.poll())
    }

    @Test
    fun theRightCertificateOnTheWrongHostIsRefused() {
        val elsewhere = selfSigned("recorder", "dns:elsewhere.example")
        assertEquals(false, post(serve(elsewhere), trusting(elsewhere)))
        assertNull(received.poll())
    }

    // What a client does that pins the exact certificate: the address may be
    // one the certificate never heard of, the certificate may not.
    @Test
    fun aPinnedCertificateIsEnoughAndNecessary() {
        val recorder = selfSigned("recorder", "dns:elsewhere.example")
        val pinned = SSLContext.getInstance("TLS").apply { init(null, arrayOf(Pin(recorder.getCertificate("recorder"))), null) }
        assertEquals(true, post(serve(recorder), pinned))
        assertEquals(false, post(serve(selfSigned("impostor", "ip:127.0.0.1")), pinned))
        assertEquals(1, received.size)
    }

    private class Pin(private val expected: Certificate) : X509ExtendedTrustManager() {
        private fun check(chain: Array<out X509Certificate>) {
            if (chain.first() != expected) throw CertificateException("not the pinned certificate")
        }

        override fun checkServerTrusted(chain: Array<out X509Certificate>, authType: String) = check(chain)
        override fun checkServerTrusted(chain: Array<out X509Certificate>, authType: String, socket: Socket?) = check(chain)
        override fun checkServerTrusted(chain: Array<out X509Certificate>, authType: String, engine: SSLEngine?) = check(chain)
        override fun checkClientTrusted(chain: Array<out X509Certificate>, authType: String) = throw CertificateException()
        override fun checkClientTrusted(chain: Array<out X509Certificate>, authType: String, socket: Socket?) = throw CertificateException()
        override fun checkClientTrusted(chain: Array<out X509Certificate>, authType: String, engine: SSLEngine?) = throw CertificateException()
        override fun getAcceptedIssuers() = emptyArray<X509Certificate>()
    }

    @Test
    fun theOptionReachesTheBatchAndDoesNotOutliveIt() {
        val recorder = selfSigned("recorder", "ip:127.0.0.1")
        val url = serve(recorder)
        Trail.init { endpoint = url; captureCrashes = false; sslContext = trusting(recorder) }
        Trail.step("checked")
        Trail.flush()
        assertContains(assertNotNull(received.poll(10, TimeUnit.SECONDS)), "checked")

        Trail.init { endpoint = url; captureCrashes = false }
        Trail.step("unchecked")
        Trail.flush()
        assertNull(received.poll(2, TimeUnit.SECONDS))
    }
}
