/*
Copyright 2026 Upbound Inc.
*/

package pki

import (
	"slices"
	"strings"

	"github.com/crossplane/upjet/v2/pkg/config"
	"github.com/hashicorp/go-secure-stdlib/parseutil"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

var rootCertIssuerID = config.Reference{
	TerraformName: "vault_pki_secret_backend_root_cert",
	Extractor:     `github.com/crossplane/upjet/v2/pkg/resource.ExtractParamPath("issuer_id", true)`,
}

// Configure configures the pki group resources.
func Configure(p *config.Provider) {
	// The ID is derived from the arguments below only on create, so an in-place
	// change would write to the new target while still observing the old one.
	p.AddResourceConfigurator("vault_pki_secret_backend_config_issuers", func(r *config.Resource) {
		r.TerraformResource.Schema["backend"].ForceNew = true
		// Vault stores the default issuer by ID even when it is set by name, so
		// a name never matches the observed value and would be written on every
		// reconcile. Reference the ID instead.
		r.References["default"] = rootCertIssuerID
	})

	p.AddResourceConfigurator("vault_pki_secret_backend_issuer", func(r *config.Resource) {
		r.TerraformResource.Schema["issuer_ref"].ForceNew = true
		r.References["issuer_ref"] = rootCertIssuerID
		// Vault returns the usages sorted, so any other order is written on
		// every reconcile.
		r.TerraformResource.Schema["usage"].DiffSuppressFunc = suppressEqualUsages
	})

	// The JKS and PKCS12 bundle passwords are plain strings upstream. Mark
	// them sensitive to generate *SecretRef fields instead of storing them in
	// clear text in the spec and status.
	for _, name := range []string{
		"vault_pki_secret_backend_cert",
		"vault_pki_secret_backend_root_cert",
		"vault_pki_secret_backend_root_sign_intermediate",
		"vault_pki_secret_backend_sign",
	} {
		p.AddResourceConfigurator(name, func(r *config.Resource) {
			for _, key := range []string{"jks_password", "pkcs12_password"} {
				r.TerraformResource.Schema[key].Sensitive = true
			}
		})
	}

	p.AddResourceConfigurator("vault_pki_secret_backend_role", func(r *config.Resource) {
		// Vault returns 0 for a zero not_before_duration, which the Terraform
		// provider reads back as "", so "0s" in the spec would be written on
		// every reconcile.
		r.TerraformResource.Schema["not_before_duration"].DiffSuppressFunc = suppressEmptyZeroDuration
	})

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

// suppressEmptyZeroDuration treats an empty value and a zero duration such as
// "0s" or "0" as equal.
func suppressEmptyZeroDuration(_, o, n string, _ *schema.ResourceData) bool {
	return isZeroDuration(o) && isZeroDuration(n)
}

func isZeroDuration(s string) bool {
	if s == "" {
		return true
	}
	d, err := parseutil.ParseDurationSecond(s)
	return err == nil && d == 0
}

// suppressEqualUsages compares the comma separated usages as a set, the way
// Vault stores them.
func suppressEqualUsages(_, o, n string, _ *schema.ResourceData) bool {
	if o == "" || n == "" {
		return false
	}
	return slices.Equal(sortedUsages(o), sortedUsages(n))
}

func sortedUsages(s string) []string {
	usages := strings.Split(s, ",")
	for i := range usages {
		usages[i] = strings.TrimSpace(usages[i])
	}
	slices.Sort(usages)
	return usages
}
