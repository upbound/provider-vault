#!/usr/bin/env bash
set -aeuo pipefail

# The issuer can't be observed once its mount is gone, so it must be deleted before the Mount.
${KUBECTL} delete secretbackendissuer.pki.vault.m.upbound.io/pki-secretbackendissuer --ignore-not-found --timeout=5m
