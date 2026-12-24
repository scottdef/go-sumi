terraform {
  required_providers {
    github = { source = "integrations/github" }
  }
}

resource "github_repository" "sumi" {
  name       = "sumi"
  visibility = "public"
  has_issues = true
}

resource "github_issue_label" "budget" { # budget-alert.yml files issues under it
  repository = github_repository.sumi.name
  name       = "budget"
  color      = "b60205"
}

resource "github_branch_protection" "main" {
  repository_id = github_repository.sumi.node_id
  pattern       = "main"
  required_status_checks {
    strict   = true
    contexts = ["build"]
  }
}
