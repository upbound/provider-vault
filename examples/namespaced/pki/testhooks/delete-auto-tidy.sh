#!/usr/bin/env bash
set -aeuo pipefail

# The auto-tidy configuration can't be observed once its mount is gone, so it
# must be deleted before the Mount.
${KUBECTL} delete secretbackendconfigautotidy.pki.vault.m.upbound.io/pki-auto-tidy --namespace vault --ignore-not-found --timeout=5m
