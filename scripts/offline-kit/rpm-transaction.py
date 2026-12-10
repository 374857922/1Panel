#!/usr/bin/env python3
"""Resolve and install only new RPMs from a verified local repository."""
import ctypes
import os
import sys
import dnf
import dnf.transaction

ALLOWED = {"coreutils","bash","sed","grep","tar","gzip","iproute","util-linux",
           "procps-ng","python3","curl","openssl","ca-certificates","zip",
           "unzip","findutils","diffutils","gawk","iptables"}

def main():
    if len(sys.argv) < 4 or os.geteuid() != 0:
        raise SystemExit("Usage: rpm-transaction.py REPO CACHE PACKAGE...")
    repo, cache = sys.argv[1:3]
    names = sys.argv[3:]
    if not set(names) <= ALLOWED:
        raise SystemExit("Unknown package request")
    # Enter a fresh network namespace before opening any package repository.
    # Use libc directly: minimal RPM hosts may need util-linux/unshare itself.
    libc = ctypes.CDLL(None, use_errno=True)
    libc.unshare.argtypes = [ctypes.c_int]
    libc.unshare.restype = ctypes.c_int
    if libc.unshare(0x40000000) != 0:  # Linux CLONE_NEWNET
        raise SystemExit("Cannot isolate RPM transaction network: " + os.strerror(ctypes.get_errno()))
    with dnf.Base() as base:
        base.conf.cachedir = cache
        base.conf.persistdir = os.path.join(cache, "persist")
        base.conf.reposdir = []
        base.conf.plugins = False
        base.conf.install_weak_deps = False
        base.conf.assumeyes = True
        base.conf.gpgcheck = True
        base.conf.localpkg_gpgcheck = True
        base.conf.logdir = cache
        local = base.repos.add_new_repo("fleet-local", base.conf, baseurl=["file://" + repo])
        local.gpgcheck = True
        local.repo_gpgcheck = False  # Independent outer media signature covers metadata.
        base.fill_sack(load_system_repo=True, load_available_repos=True)
        for name in names:
            base.install(name, strict=True)
        base.resolve(allow_erasing=False)
        if base.transaction.remove_set:
            raise SystemExit("Refusing removal, upgrade or replacement")
        for item in base.transaction:
            if item.action != dnf.transaction.PKG_INSTALL:
                raise SystemExit("Refusing non-install transaction: " + str(item))
            print("INSTALL", item.pkg)
        packages = list(base.transaction.install_set)
        if not packages:
            return
        base.download_packages(packages)
        for pkg in packages:
            result, message = base.package_signature_check(pkg)
            if result != 0:
                raise SystemExit("RPM signature not trusted: " + str(pkg) + ": " + message)
        base.do_transaction()

if __name__ == "__main__":
    main()
