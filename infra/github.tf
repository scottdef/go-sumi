terraform {
  required_providers {
    github = { source = "integrations/github", version = "~> 6.13" }
  }
}

# The token comes from the environment: GITHUB_TOKEN=$(gh auth token).
provider "github" {
  owner = "scottdef"
}

resource "github_repository" "sumi" {
  name         = "go-sumi"
  visibility   = "public"
  has_issues   = true
  has_projects = true # as GitHub made it; listed so a plan leaves them be
  has_wiki     = true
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
