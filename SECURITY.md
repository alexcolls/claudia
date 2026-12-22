# Security policy

## Reporting a vulnerability

Report it privately through [GitHub](https://github.com/alexcolls/claudia/security/advisories/new) (Security tab, then **Report a vulnerability**). Please don't open a public issue.

Say what an attacker needs, such as access to the UI, control of an agent's output or a malicious repository, and what they gain. Claudia has one maintainer, so please allow some time for a reply.

## Supported versions

Only the newest release gets fixes. To upgrade, run the installer again.

## What counts

Claudia runs AI agents that execute code and read untrusted content, so some risks come with the design. The README's [Do these before running real work](README.md#do-these-before-running-real-work) section lists them:

- Agents can read their own API keys.
- Anyone who gets into the UI effectively has root on the server.
- Agents have open internet access.
- An agent can plant git config that runs while Claudia pushes.

Report anything that goes beyond those, for example:

- Getting into the UI or API without the password
- An agent reaching another agent's files, credentials or session, or reaching the control plane other than through the approval endpoint
- Agent output that runs script in the UI
- An agent getting around its permission mode or the approval step
- Secrets showing up in logs, API responses or an agent's environment
