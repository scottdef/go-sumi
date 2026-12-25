#!/usr/bin/env python3
"""PreToolUse guard: makes Claude Code ask before risky actions.

It reads the hook payload on stdin and prints either nothing (no opinion:
the normal permission rules apply) or an "ask" decision. It never allows
or denies anything, so it can only add prompts, never remove them. If it
fails for any reason, it asks.

It asks before:
  - root or elevated access (sudo, su, doas, pkexec, run0);
  - npm and the other JS package managers;
  - remote git push, PRs and other GitHub writes (gh);
  - adding Go dependencies, even when chained after other commands;
  - writes to non-local hosts (curl/wget/httpie with a write method or a
    body), cloud and SaaS CLIs, and MCP connector tools that write;
  - payment, banking or crypto CLIs and APIs;
  - JavaScript frameworks or CDN scripts not listed in js-allow.txt.

Settings-file rules catch the plain forms; this catches the chained,
wrapped and quoted ones (for example `export X=1 && sudo ...`).
"""
import json
import os
import re
import sys

HERE = os.path.dirname(os.path.abspath(__file__))

# A command word at a command position: the start, after a separator,
# inside $( ) or backticks, or inside a quoted `bash -c "..."`, optionally
# after env assignments and wrappers like env, exec, nohup, time, xargs.
POS = r"(?:^|[;&|(\n`'\"]|\$\()\s*(?:(?:[A-Za-z_][A-Za-z0-9_]*=\S*|env(?:\s+-\S+)*|exec|nohup|time|command|builtin|nice|xargs(?:\s+-\S+)*)\s+)*"


def cmd(words):
    return re.compile(POS + r"(?:\S*/)?(?:" + words + r")(?=\s|$|[;&|)`'\"])")


ELEVATED = cmd(r"sudo|su|doas|pkexec|run0|sudoedit")
JS_PM = cmd(r"npm|npx|yarn|yarnpkg|pnpm|pnpx|bun|bunx|deno|corepack|volta|nvm")
GIT_PUSH = re.compile(POS + r"git(?:\s+-\S+(?:\s+\S+)?)*\s+push\b")
GH = cmd(r"gh|hub|glab")
GO_DEP = re.compile(POS + r"go\s+(?:get|mod\s+edit|install\s+\S+@)")
CLOUD = cmd(
    r"aws|gcloud|gsutil|bq|az|kubectl|helm|terraform|tofu|pulumi|flyctl|fly|"
    r"vercel|netlify|heroku|doctl|wrangler|firebase|supabase|railway|render|"
    r"docker\s+push|podman\s+push|twine|cargo\s+publish|gem\s+push"
)
MONEY_CLI = cmd(r"stripe|paypal|braintree|square|coinbase|cast|solana|bitcoin-cli")
MONEY_HOST = re.compile(
    r"(?:api\.stripe\.com|paypal\.com|squareup\.com|braintreegateway\.com|"
    r"plaid\.com|coinbase\.com|binance\.|kraken\.com|wise\.com|venmo\.com)",
    re.I,
)
HTTP_TOOL = cmd(r"curl|wget|http|https|xh|httpie")
WRITE_FLAG = re.compile(
    r"(?:-X\s*|--request[\s=]+|--method[\s=]+)['\"]?(?:POST|PUT|PATCH|DELETE)\b"
    r"|\s(?:-d|-F|-T|--data\S*|--form\S*|--json|--upload-file|--post-data|--post-file|--body-data)(?=[\s=]|$)"
    r"|(?:^|\s)(?:POST|PUT|PATCH|DELETE)\s+\S+",
    re.I,
)
URL = re.compile(r"https?://([^/\s'\"?#:]+|\[[^\]]+\])", re.I)
LOCAL = re.compile(r"^(?:localhost|127\.\d+\.\d+\.\d+|\[::1\]|::1|[\w.-]+\.localhost|[\w.-]+\.test)$", re.I)

# MCP tools whose names say they write somewhere.
MCP_WRITE = re.compile(
    r"(?:create|update|delete|trash|share|send|publish|write|edit|append|batch|"
    r"insert|copy|upload|reply|resolve|pin|add|rename|remove|move|clear|post|"
    r"submit|form_input|file_upload|javascript|request_access|str_replace)",
    re.I,
)

CDN = re.compile(
    r"(?:unpkg\.com|cdn\.jsdelivr\.net|cdnjs\.cloudflare\.com|esm\.sh|"
    r"cdn\.skypack\.dev|jspm\.io|ajax\.googleapis\.com|code\.jquery\.com|"
    r"cdn\.tailwindcss\.com|stackpath\.bootstrapcdn\.com)",
    re.I,
)
FRAMEWORKS = (
    "react", "react-dom", "vue", "angular", "svelte", "solid-js", "preact",
    "jquery", "alpinejs", "htmx", "htmx.org", "lit", "ember", "backbone",
    "next", "nuxt", "astro", "remix", "qwik", "mithril", "tailwindcss",
    "bootstrap", "d3", "chart.js", "three", "lodash", "axios", "echarts",
)
JS_FILE = re.compile(r"\.(?:html?|m?[jt]sx?|cjs|vue|svelte|astro)$", re.I)


def allowed_js():
    try:
        with open(os.path.join(HERE, "js-allow.txt")) as f:
            return {l.split("#")[0].strip().lower() for l in f} - {""}
    except OSError:
        return set()


def ask(reason):
    print(json.dumps({
        "hookSpecificOutput": {
            "hookEventName": "PreToolUse",
            "permissionDecision": "ask",
            "permissionDecisionReason": "ask-guard: " + reason,
        }
    }))
    sys.exit(0)


def check_bash(c):
    if ELEVATED.search(c):
        ask("root or elevated access (sudo/su/doas/pkexec)")
    if JS_PM.search(c):
        ask("npm or another JS package manager")
    if GIT_PUSH.search(c):
        ask("remote git push")
    if GH.search(c):
        ask("GitHub/GitLab CLI (PRs, issues, API writes)")
    if GO_DEP.search(c):
        ask("adding or changing a Go dependency")
    if MONEY_CLI.search(c) or MONEY_HOST.search(c):
        ask("a payment, banking or crypto service")
    if CLOUD.search(c):
        ask("a cloud or SaaS CLI that can change remote state")
    if HTTP_TOOL.search(c):
        hosts = [h for h in URL.findall(c) if not LOCAL.match(h)]
        if hosts and WRITE_FLAG.search(c):
            ask("an HTTP write to a remote host: " + ", ".join(sorted(set(hosts))))
        if CDN.search(c):
            ask("downloading a script from a JavaScript CDN")


def check_write(path, text):
    if not text:
        return
    if os.path.basename(path) in ("package.json", "package-lock.json", "yarn.lock", "pnpm-lock.yaml"):
        ask("changing a JS package manifest")
    if not JS_FILE.search(path):
        return
    ok = allowed_js()
    for m in re.finditer(r"<script[^>]*\bsrc\s*=\s*['\"]?\s*(?:https?:)?//([^/'\"\s>]+)", text, re.I):
        if not LOCAL.match(m.group(1)):
            ask("a <script> loaded from " + m.group(1))
    if CDN.search(text):
        ask("a reference to a JavaScript CDN")
    names = set()
    for m in re.finditer(
        r"(?:\bfrom\s*|\bimport\s*\(?\s*|\brequire\s*\(\s*)['\"]([@\w][\w./@-]*)['\"]", text
    ):
        spec = m.group(1)
        names.add(spec.split("/")[0] if not spec.startswith("@") else "/".join(spec.split("/")[:2]))
    for m in re.finditer(r"<script[^>]*\bsrc\s*=\s*['\"]?([^'\"\s>]+)", text, re.I):
        base = os.path.basename(m.group(1)).lower()
        for fw in FRAMEWORKS:
            if base.startswith(fw + ".") or base.startswith(fw + "-") or base.startswith(fw + "@"):
                names.add(fw)
    bad = sorted(n for n in names if n.lower() in FRAMEWORKS and n.lower() not in ok)
    if bad:
        ask("a JavaScript framework not in .claude/hooks/js-allow.txt: " + ", ".join(bad))


def main():
    data = json.load(sys.stdin)
    tool = data.get("tool_name", "")
    ti = data.get("tool_input") or {}
    if tool == "Bash":
        check_bash(ti.get("command", ""))
    elif tool in ("Write", "Edit", "MultiEdit", "NotebookEdit"):
        path = ti.get("file_path") or ti.get("notebook_path") or ""
        if tool == "Write":
            check_write(path, ti.get("content", ""))
        elif tool == "Edit":
            check_write(path, ti.get("new_string", ""))
        elif tool == "MultiEdit":
            check_write(path, "\n".join(e.get("new_string", "") for e in ti.get("edits", [])))
        else:
            check_write(path, ti.get("new_source", ""))
    elif tool == "WebFetch":
        if CDN.search(ti.get("url", "")):
            ask("fetching from a JavaScript CDN")
    elif tool.startswith("mcp__"):
        if MCP_WRITE.search(tool.split("__", 2)[-1]):
            ask("an MCP connector call that writes to an external service")


try:
    main()
except SystemExit:
    raise
except Exception as e:  # fail closed: ask rather than let it through
    ask("guard error (%s); asking to be safe" % type(e).__name__)
