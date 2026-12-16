#!/usr/bin/env python3
"""Read one 1Panel v1 site locally. The only optional connection is loopback TLS."""
import argparse
import base64
import datetime
import hashlib
import json
import pathlib
import re
import socket
import sqlite3
import ssl
import sys
from contextlib import closing


def hostname(value):
    name = value.lower().rstrip(".")
    if len(name) > 253 or "." not in name or not all(
        re.fullmatch(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?", part)
        for part in name.split(".")
    ):
        raise ValueError("Use a DNS hostname, without a scheme, path or port.")
    return name


def fingerprint(pem):
    if not pem:
        return None
    # Only the first public certificate identifies what OpenResty should serve.
    end = "-----END CERTIFICATE-----"
    first, marker, _ = pem.partition(end)
    start = "-----BEGIN CERTIFICATE-----"
    if not marker or not first.strip().startswith(start):
        raise ValueError("Cannot identify the panel leaf certificate.")
    body = "".join(first.strip()[len(start):].split())
    if not body:
        raise ValueError("Empty certificate.")
    return hashlib.sha256(base64.b64decode(body, validate=True)).hexdigest()


def inventory(path, name):
    name = hostname(name)
    with closing(sqlite3.connect(path.resolve().as_uri() + "?mode=ro", uri=True, timeout=2)) as db:
        db.execute("PRAGMA query_only=ON")
        db.execute("BEGIN")
        sites = db.execute("""
            SELECT id, website_ssl_id FROM websites WHERE lower(primary_domain)=?
            OR id IN (SELECT website_id FROM website_domains WHERE lower(domain)=?)
            LIMIT 2
        """, (name, name)).fetchall()
        if len(sites) != 1:
            raise ValueError("Expected exactly one matching website.")
        site, binding = sites[0]
        if not binding:
            raise ValueError("No certificate bound to this site.")
        row = db.execute("""
            SELECT auto_renew, expire_date, pem FROM website_ssls WHERE id=?
        """, (binding,)).fetchone()
        if not row:
            raise ValueError("Certificate binding is incomplete.")
        count = db.execute("SELECT count(*) FROM websites WHERE website_ssl_id=?", (binding,)).fetchone()[0]
    renew, expiry, leaf = row
    if expiry:
        # SQLite can return either a space or T and a fractional timestamp.
        raw = expiry.replace(" ", "T").replace("Z", "+00:00")
        raw = re.sub(r"\.\d+(?=[+-])", "", raw)
        raw = re.sub(r"([+-]\d\d):(\d\d)$", r"\1\2", raw)
        expiry = datetime.datetime.strptime(raw, "%Y-%m-%dT%H:%M:%S%z").astimezone(
            datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    return {
        "format": "certflow.1panel-v1.site/1", "hostname": name,
        "checked": datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "siteId": site, "certificateId": binding, "boundSites": count,
        "autoRenew": bool(renew) if renew in (0, 1) else None,
        "expires": expiry or None, "panelSha256": fingerprint(leaf),
        "localSha256": None,
    }


def local_leaf(name):
    context = ssl.create_default_context()
    with socket.create_connection(("127.0.0.1", 443), timeout=5) as sock:
        with context.wrap_socket(sock, server_hostname=name) as tls:
            return hashlib.sha256(tls.getpeercert(binary_form=True)).hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("hostname")
    parser.add_argument("--db", type=pathlib.Path, default=pathlib.Path("/opt/1panel/db/1Panel.db"))
    parser.add_argument("--check-local", action="store_true", help="Check trusted HTTPS at 127.0.0.1:443 with site SNI")
    args = parser.parse_args()
    try:
        data = inventory(args.db, args.hostname)
        if args.check_local:
            try:
                data["localSha256"] = local_leaf(data["hostname"])
            except OSError:
                print("Local HTTPS verification unavailable. Reporting panel metadata only.", file=sys.stderr)
        print(json.dumps(data, separators=(",", ":")))
    except (sqlite3.Error, OSError, ValueError, TypeError, AttributeError):
        print("Unable to read one bound site. Check the hostname, v1 database path and certificate data.", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
