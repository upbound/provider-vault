package vault

import "github.com/crossplane/upjet/v2/pkg/config"

// Configure applies the hand-written resource configurations for the
// resources in the root vault group.
func Configure(p *config.Provider) {
	p.AddResourceConfigurator("vault_namespace", func(r *config.Resource) {
		r.Kind = "VaultNamespace"
		r.ShortGroup = "vault"
	})

	p.AddResourceConfigurator("vault_raft_snapshot_agent_config", func(r *config.Resource) {
		// The upstream Terraform schema declares the cloud storage
		// credentials as plain strings. They are secrets, so mark them
		// sensitive to generate *SecretRef fields instead of storing
		// them in clear text in the spec.
		for _, key := range []string{
			"aws_secret_access_key",
			"aws_session_token",
			"azure_account_key",
			"google_service_account_key",
		} {
			r.TerraformResource.Schema[key].Sensitive = true
		}

		// aws_secret_access_key_wo is a write-only Terraform field with no
		// persisted state, which upjet can't represent;
		// aws_secret_access_key covers the same input. Marking it sensitive
		// before moving it to status drops it from the CRD.
		r.TerraformResource.Schema["aws_secret_access_key_wo"].Sensitive = true
		config.MoveToStatus(r.TerraformResource, "aws_secret_access_key_wo", "secrets_wo_version")
	})
}
