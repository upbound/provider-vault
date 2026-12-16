/*
Copyright 2026 Upbound Inc.
*/

package cert

import "github.com/crossplane/upjet/v2/pkg/config"

// Configure configures the cert group resources.
func Configure(p *config.Provider) {
	p.AddResourceConfigurator("vault_cert_auth_backend_role", func(r *config.Resource) {
		// certificate_wo is a write-only Terraform field with no persisted
		// state, which upjet can't represent; certificate covers the same
		// input. It stays in the runtime schema because create and update
		// call .AsString() on GetRawConfigAt("certificate_wo") when
		// certificate is unset, which panics if the path is missing.
		// Marking it sensitive before moving it to status drops it from
		// the CRD.
		r.TerraformResource.Schema["certificate"].ConflictsWith = nil
		r.TerraformResource.Schema["certificate"].AtLeastOneOf = nil
		r.TerraformResource.Schema["certificate_wo"].Sensitive = true
		r.TerraformResource.Schema["certificate_wo"].ConflictsWith = nil
		r.TerraformResource.Schema["certificate_wo"].AtLeastOneOf = nil
		r.TerraformResource.Schema["certificate_wo"].RequiredWith = nil
		r.TerraformResource.Schema["certificate_wo_version"].RequiredWith = nil
		config.MoveToStatus(r.TerraformResource, "certificate_wo", "certificate_wo_version")
	})
}
