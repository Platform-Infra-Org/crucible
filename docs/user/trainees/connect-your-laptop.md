---
title: Connect your laptop
roles: [trainee]
covers: [route:/connect, feature:agent]
order: 40
---
# Connect your laptop

Laptop and cluster labs run through `crucible agent`, a small program you start on your own machine. It needs Docker with the
compose plugin, on macOS, Linux, or Windows with WSL2.

## Pairing

1. Get `crucible` for your platform from your admin.
2. Choose **Connect your laptop** at the top of the **Labs** page (it is also in your user card: your name at the top right), then **Generate pairing token**.
3. Copy the command Crucible shows and run it in a terminal. Leave it running while you do labs.

The page opens with its status, and says *Agent connected. Your forge is lit.* once the agent has reached Crucible.

The command passes the token in an environment variable, `CRUCIBLE_TOKEN`, not as an argument, so other people on
the same machine can't read it from the process list. The token is shown once; generate a new one if you lose it.

## One agent at a time

A new token replaces the old one, and the old one stops working. Run one agent per account: starting it on another
laptop disconnects this one. While your agent is connected, **Generate pairing token** asks you to confirm first,
because a new token disconnects it until you run the new command.

## Revoking

**Revoke pairing** (the last line of the same page, under *Lost a laptop, or done with labs?*) disconnects your agent and voids its token. Labs already running on your laptop
keep running until they go idle or reach their time limit. When someone leaves the company, an admin can revoke their
pairing too.

## Cluster labs

Open **Cluster labs** on the page for the details. The agent also reads your kubeconfig (`--kubeconfig`, else `KUBECONFIG`, else `~/.kube/config`) and tells Crucible
the names of its contexts and their servers, never your credentials. A cluster lab connects through the agent, so
your cloud logins (`aws`, `gcloud`) work as they do for `kubectl`. The agent also reads `~/.crucible/kubeconfig`.
No cluster yet? Run `crucible agent cluster up` to make a Kubernetes cluster called `crucible` on this laptop (it
needs Docker). It shows up as `kind-crucible` within a few seconds, and it never touches `~/.kube/config`.
`crucible agent cluster down` removes it. `--name` picks another name.
