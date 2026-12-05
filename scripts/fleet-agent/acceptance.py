#!/usr/bin/env python3
"""Read-only smoke test against an installed Core and at least two real Agents.

Credentials are taken from environment, not arguments, and never printed.
No deployment, restore, upgrade or shell commands are dispatched.
"""
import argparse
import json
import os
import ssl
import sys
import datetime
import urllib.error
import urllib.parse
import urllib.request


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--core", required=True, help="HTTPS Core origin, e.g. https://panel.internal:9443")
    parser.add_argument("--nodes", nargs="+", required=True, help="At least two canonical registered node names")
    parser.add_argument("--ca", help="Optional trusted TLS CA PEM")
    parser.add_argument("--timeout", type=int, default=30)
    parser.add_argument("--require-mixed-arch", action="store_true", help="Require live amd64 AND arm64 nodes")
    parser.add_argument("--require-distinct-distros", action="store_true", help="Require at least two observed distro IDs")
    parser.add_argument("--image", action="append", default=[], help="Optional cached image to inspect on each node; does not pull")
    parser.add_argument("--report", help="Write a new JSON evidence file (exclusive creation; no credentials)")
    parser.add_argument("--require-environment", action="store_true", help="Require the new environment inventory fields")
    args = parser.parse_args()
    url = urllib.parse.urlsplit(args.core)
    if url.scheme != "https" or not url.hostname or url.username or url.password or url.query or url.fragment or url.path not in ("", "/"):
        parser.error("--core must be an HTTPS origin without user information or path")
    if len(set(args.nodes)) < 2 or len(set(args.nodes)) != len(args.nodes):
        parser.error("provide at least two distinct node names")
    cookie = os.environ.get("FLEET_TEST_COOKIE", "")
    csrf = os.environ.get("FLEET_TEST_CSRF", "")
    if not cookie or not csrf:
        parser.error("set FLEET_TEST_COOKIE and FLEET_TEST_CSRF in a private shell")
    context = ssl.create_default_context(cafile=args.ca)
    opener = urllib.request.build_opener(urllib.request.HTTPSHandler(context=context), NoRedirect())
    origin = args.core.rstrip("/")
    if not 1 <= args.timeout <= 180 or len(args.image) > 32 or len(set(args.image)) != len(args.image):
        parser.error("invalid timeout or image list")
    failures = []
    evidence = []
    platforms = []
    started = datetime.datetime.now(datetime.timezone.utc).isoformat()

    node_ids = {}

    def request(path, node="local", payload=None, expected_id=None):
        body = None if payload is None else json.dumps(payload).encode()
        headers = {
            "Cookie": cookie, "X-CSRF-Token": csrf,
            "Content-Type": "application/json", "Accept": "application/json",
            "CurrentNode": urllib.parse.quote(node, safe=""),
        }
        binding = expected_id if expected_id is not None else node_ids.get(node)
        if binding:
            headers["X-Fleet-Node-ID"] = binding
        req = urllib.request.Request(origin + "/api/v2" + path, data=body, headers=headers)
        with opener.open(req, timeout=args.timeout) as response:
            data = response.read(4 * 1024 * 1024 + 1)
        if len(data) > 4 * 1024 * 1024:
            raise ValueError("response too large")
        result = json.loads(data)
        if result.get("code") != 200:
            raise ValueError("native response was not successful")
        return result.get("data")

    def check(label, fn):
        try:
            result = fn()
            print("PASS", label, flush=True)
            evidence.append({"check": label, "state": "pass"})
            return result
        except (OSError, ValueError, TypeError, KeyError) as exc:
            # Avoid dumping response bodies, which may contain private config.
            print("FAIL", label, type(exc).__name__, flush=True)
            failures.append(label)
            evidence.append({"check": label, "state": "fail", "errorType": type(exc).__name__})
            return None

    found = {}
    after = ""
    for _ in range(100):
        rows = check("registry page", lambda: request("/core/fleet/nodes?" + urllib.parse.urlencode({"limit": 50, "after": after})))
        if not isinstance(rows, list):
            break
        found.update({row["name"]: row for row in rows})
        if len(rows) < 50:
            break
        after = rows[-1]["id"]
    check("resource inventory", lambda: request("/core/fleet/inventory/resources?limit=50"))
    identities = set()
    for name in args.nodes:
        row = found.get(name)
        if not row or row.get("state") != "approved":
            failures.append(name + ": registry")
            print("FAIL", name, "not approved or not found", flush=True)
            continue
        node_id = row["id"]
        if node_id in identities:
            failures.append(name + ": duplicate identity")
            continue
        identities.add(node_id)
        node_ids[name] = node_id

        def reject_wrong_identity():
            try:
                request("/settings/search", name, {}, expected_id="00000000-0000-4000-8000-000000000001")
            except urllib.error.HTTPError as exc:
                if exc.code == 409:
                    return True
                raise
            raise ValueError("wrong identity accepted")

        check(name + " wrong identity rejected", reject_wrong_identity)

        def reject_local_fallback():
            try:
                request("/settings/search", "local", {}, expected_id=node_id)
            except urllib.error.HTTPError as exc:
                if exc.code == 409:
                    return True
                raise
            raise ValueError("remote identity fell back to local Agent")

        check(name + " local fallback rejected", reject_local_fallback)

        def health():
            result = request("/core/fleet/nodes/" + node_id + "/health")
            if result.get("connectivity") != "online" or result.get("health", {}).get("nodeId") != node_id:
                raise ValueError("wrong or offline node")
            if "panel-proxy" not in result["health"].get("capabilities", []):
                raise ValueError("native proxy unavailable")
            return result

        observation = check(name + " health identity", health)
        if observation:
            h = observation["health"]
            platforms.append({"name": name, "arch": h.get("arch"), "os": h.get("os"),
                              "distribution": h.get("distribution"), "distributionVersion": h.get("distributionVersion"),
                              "fleetVersion": h.get("version")})
            if args.require_environment:
                def environment():
                    env = h.get("environment")
                    if not isinstance(env, dict) or not env.get("systemd") or not env.get("nativeAgentSocket"):
                        raise ValueError("required environment metadata missing")
                    return True
                check(name + " environment inventory", environment)
        check(name + " settings", lambda: request("/settings/search", name, {}))
        check(name + " dashboard", lambda: request("/dashboard/base/os", name))
        check(name + " Docker list", lambda: request("/containers/status", name))
        check(name + " Compose list", lambda: request("/containers/compose/search", name, {"page": 1, "pageSize": 5, "name": ""}))
        check(name + " apps", lambda: request("/apps/installed/search", name, {"page": 1, "pageSize": 5, "name": ""}))
        check(name + " file existence", lambda: request("/files/batch/check", name, {"paths": ["/etc/os-release"]}))
        check(name + " tasks", lambda: request("/logs/tasks/search", name, {"page": 1, "pageSize": 5, "type": "", "status": ""}))
        check(name + " backup options", lambda: request("/backups/options", name))
        check(name + " process snapshot", lambda: request("/process/snapshot", name, {"type": "ps", "pid": 1}))
        check(name + " network snapshot", lambda: request("/process/snapshot", name, {"type": "net", "port": 65535}))
        check(name + " SSH snapshot", lambda: request("/process/snapshot", name, {"type": "ssh", "loginUser": ""}))
        if args.image:
            def image_platform():
                report = request("/core/fleet/batch/docker/platform", payload={"targets": [node_id], "images": args.image})
                if not isinstance(report, list) or len(report) != 1 or report[0].get("nodeId") != node_id or report[0].get("state") != "checked":
                    raise ValueError("image platform inventory unavailable")
                images = report[0].get("report", {}).get("images", [])
                if [item.get("image") for item in images] != args.image:
                    raise ValueError("image inventory mismatch")
                if any(item.get("state") not in ("match", "not_local", "mismatch", "variant_unverified", "unknown") for item in images):
                    raise ValueError("invalid image state")
                # This verifies the read-only API, not the deployability of any image.
                return True
            check(name + " local image platform inventory", image_platform)
    if args.require_mixed_arch and not {"amd64", "arm64"} <= {p["arch"] for p in platforms if p["os"] == "linux"}:
        failures.append("mixed Linux architectures not observed")
    if args.require_distinct_distros and len({p["distribution"] for p in platforms if p["distribution"]}) < 2:
        failures.append("distinct Linux distributions not observed")
    if args.report:
        # Never include response payloads, credentials, socket paths or IPs.
        report = {"startedAt": started, "finishedAt": datetime.datetime.now(datetime.timezone.utc).isoformat(),
                  "result": "fail" if failures else "pass", "platforms": platforms,
                  "checks": evidence, "failures": failures}
        try:
            fd = os.open(args.report, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
            with os.fdopen(fd, "w", encoding="utf-8") as output:
                json.dump(report, output, ensure_ascii=False, indent=2)
                output.write("\n")
        except OSError:
            failures.append("unable to create new report file")
    print("RESULT", "FAIL" if failures else "PASS", "checks_failed=" + str(len(failures)))
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())
