#!/usr/bin/env bash
set -aeuo pipefail

# The auto-tidy configuration can't be observed once its mount is gone, so it
# must be deleted before the Mount.
${KUBECTL} delete secretbackendconfigautotidy.pki.vault.upbound.io/pki-auto-tidy --ignore-not-found --timeout=5m
