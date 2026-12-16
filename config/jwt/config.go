/*
Copyright 2026 Upbound Inc.
*/

package jwt

import "github.com/crossplane/upjet/v2/pkg/config"

// Configure configures the jwt group resources.
func Configure(p *config.Provider) {
	p.AddResourceConfigurator("vault_jwt_auth_backend", func(r *config.Resource) {
		// oidc_client_id_wo is a write-only Terraform field with no
		// persisted state, which upjet can't represent; oidc_client_id
		// covers the same input. It stays in the runtime schema because
		// every config write calls .AsString() on
		// GetRawConfigAt("oidc_client_id_wo"), which panics if the path is
		// missing. Marking it sensitive before moving it to status drops it
		// from the CRD.
		r.TerraformResource.Schema["oidc_client_id"].ConflictsWith = nil
		r.TerraformResource.Schema["oidc_client_id_wo"].Sensitive = true
		r.TerraformResource.Schema["oidc_client_id_wo"].ConflictsWith = nil
		r.TerraformResource.Schema["oidc_client_id_wo_version"].RequiredWith = nil
		config.MoveToStatus(r.TerraformResource, "oidc_client_id_wo", "oidc_client_id_wo_version")
	})
}
