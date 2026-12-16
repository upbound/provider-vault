/*
Copyright 2026 Upbound Inc.
*/

package pki

import (
	"github.com/crossplane/upjet/v2/pkg/config"
	"github.com/hashicorp/go-secure-stdlib/parseutil"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// Configure configures the pki group resources.
func Configure(p *config.Provider) {
	p.AddResourceConfigurator("vault_pki_secret_backend_config_auto_tidy", func(r *config.Resource) {
		// The ID is derived from backend only on create, so an in-place change
		// writes to the new mount while still observing the old one.
		r.TerraformResource.Schema["backend"].ForceNew = true

		for _, key := range []string{
			"acme_account_safety_buffer",
			"interval_duration",
			"issuer_safety_buffer",
			"max_startup_backoff_duration",
			"min_startup_backoff_duration",
			"pause_duration",
			"revocation_queue_safety_buffer",
			"safety_buffer",
		} {
			r.TerraformResource.Schema[key].DiffSuppressFunc = suppressEqualDurations
		}
	})
}

// suppressEqualDurations compares durations the way Vault parses them: "1m",
// "1m0s" and "60" are equal, and day units are accepted.
func suppressEqualDurations(_, o, n string, _ *schema.ResourceData) bool {
	od, err := parseutil.ParseDurationSecond(o)
	if err != nil {
		return false
	}
	nd, err := parseutil.ParseDurationSecond(n)
	if err != nil {
		return false
	}
	return o != "" && n != "" && od == nd
}
