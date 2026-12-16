import hashlib
import io
import json
from pathlib import Path
import sqlite3
import sys
import tempfile
import unittest
from contextlib import redirect_stdout, redirect_stderr
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "public"))
import onepanel_v1_check as check


class TestPanelExport(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.path = Path(tmp.name) / "panel ?#.db"
        db = sqlite3.connect(self.path)
        self.addCleanup(db.close)
        self.db = db
        db.executescript("""
            CREATE TABLE websites (id, primary_domain, website_ssl_id);
            CREATE TABLE website_domains (website_id, domain);
            CREATE TABLE website_ssls (id, auto_renew, expire_date, pem, private_key);
            INSERT INTO websites VALUES (1,'one.example.org',7),(2,'other.example.org',7);
            INSERT INTO website_domains VALUES (1,'alias.example.org'),(1,'alias.example.org');
            INSERT INTO website_ssls VALUES (7,1,'2027-02-12 23:02:17.123456789+08:00',
            '-----BEGIN CERTIFICATE-----
bGVhZg==
-----END CERTIFICATE-----
-----BEGIN CERTIFICATE-----
Y2hhaW4=
-----END CERTIFICATE-----','never-export');
        """)

    def test_shared_and_alias(self):
        before = self.path.read_bytes()
        report = check.inventory(self.path, "Alias.Example.org.")
        self.assertEqual(self.path.read_bytes(), before)
        self.assertEqual(report["boundSites"], 2)
        self.assertEqual(report["siteId"], 1)
        self.assertEqual(report["expires"], "2027-02-12T15:02:17Z")
        self.assertIs(report["autoRenew"], True)
        self.assertEqual(report["panelSha256"], hashlib.sha256(b"leaf").hexdigest())
        self.assertIsNone(report["localSha256"])
        for forbidden in ("other.example.org", "never-export", "CERTIFICATE"):
            self.assertNotIn(forbidden, json.dumps(report))

    def test_ambiguous_and_missing(self):
        self.db.execute("INSERT INTO website_domains VALUES (2,'one.example.org')")
        self.db.commit()
        for name in ("one.example.org", "missing.example.org", "*.example.org"):
            with self.assertRaises(ValueError):
                check.inventory(self.path, name)
        missing = self.path.parent / "missing.db"
        with self.assertRaises(sqlite3.OperationalError):
            check.inventory(missing, "one.example.org")
        self.assertFalse(missing.exists())

    def test_incomplete_binding(self):
        self.db.execute("DELETE FROM website_ssls")
        self.db.commit()
        with self.assertRaises(ValueError):
            check.inventory(self.path, "one.example.org")
        with self.assertRaises(ValueError):
            check.fingerprint("-----BEGIN CERTIFICATE-----\n!!!!\n-----END CERTIFICATE-----")

    def test_unknown_and_failed_handshake(self):
        self.db.execute("UPDATE website_ssls SET auto_renew=NULL, expire_date=NULL, pem=NULL")
        self.db.commit()
        argv = ["check", "one.example.org", "--db", str(self.path), "--check-local"]
        out = io.StringIO()
        with patch.object(sys, "argv", argv), patch.object(check.socket, "create_connection", side_effect=OSError) as dial:
            with redirect_stdout(out), redirect_stderr(io.StringIO()):
                self.assertEqual(check.main(), 0)
            dial.assert_called_once_with(("127.0.0.1", 443), timeout=5)
        report = json.loads(out.getvalue())
        for key in ("panelSha256", "localSha256", "autoRenew", "expires"):
            self.assertIsNone(report[key])
