#!/usr/bin/env bash
set -aeuo pipefail

# The issuers configuration can't be observed once its mount is gone, so it must be deleted before the Mount.
${KUBECTL} delete secretbackendconfigissuers.pki.vault.m.upbound.io/pki-secretbackendconfigissuers --ignore-not-found --timeout=5m
