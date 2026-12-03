package io.github.lopezec007.burrow.data

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class PortalUrlTest {
    private fun ok(text: String, cleartext: Boolean = false): String =
        (PortalUrl.parse(text, cleartext) as PortalUrl.Parsed.Ok).url

    private fun bad(text: String, cleartext: Boolean = false): String =
        (PortalUrl.parse(text, cleartext) as PortalUrl.Parsed.Bad).why

    @Test fun `a bare host is https`() {
        assertEquals("https://burrow.example.com/", ok("burrow.example.com"))
        assertEquals("https://burrow.example.com:8443/", ok("  burrow.example.com:8443  "))
        assertEquals("https://192.168.0.2:8443/", ok("192.168.0.2:8443"))
        assertEquals("https://burrow.example.com/", ok("HTTPS://Burrow.Example.com:443/"))
    }

    @Test fun `what the browser showed is cut down to the portal`() {
        assertEquals("https://burrow.example.com:8443/", ok("https://burrow.example.com:8443/planner/#/list?x=1"))
        assertEquals("https://burrow.example.com/", ok("https://burrow.example.com/?next=/squirrel/"))
    }

    @Test fun `plain http only on purpose and only where it is allowed`() {
        assertTrue(bad("http://10.0.2.2:8480").contains("https"))
        assertEquals("http://10.0.2.2:8480/", ok("http://10.0.2.2:8480", cleartext = true))
        // Without a scheme it is https even where http would be allowed.
        assertEquals("https://10.0.2.2:8480/", ok("10.0.2.2:8480", cleartext = true))
    }

    @Test fun `what is not an address is refused`() {
        assertTrue(bad("").isNotEmpty())
        assertTrue(bad("ftp://burrow.example.com").isNotEmpty())
        assertTrue(bad("https://someone:secret@burrow.example.com").contains("user name"))
        assertTrue(bad("not an address").isNotEmpty())
    }

    @Test fun `the host as it is shown`() {
        assertEquals("burrow.example.com", PortalUrl.host("https://burrow.example.com/"))
        assertEquals("burrow.example.com:8443", PortalUrl.host("https://burrow.example.com:8443/"))
        assertEquals("http://10.0.2.2:8480", PortalUrl.host("http://10.0.2.2:8480/"))
        assertEquals("", PortalUrl.host(""))
    }
}
