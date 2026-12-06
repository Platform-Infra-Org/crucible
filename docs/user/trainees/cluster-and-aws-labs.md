---
title: Cluster and AWS labs
roles: [trainee]
covers: [route:/labs, feature:lab.cluster, feature:lab.aws]
order: 50
---
# Cluster and AWS labs

Not every lab runs on your laptop. The badge in the lab's header tells you where it runs.

## Cluster labs

A cluster lab runs on a Kubernetes cluster you pick under **Run it on** before you start. It costs nothing in
Crucible either way.

- **Crucible's cluster**, first in the list when your install offers it: nothing to install and no agent needed.
  You get a private virtual cluster of your own on Crucible's cluster, and you are its administrator: you can create
  namespaces, CRDs and cluster roles in it. Your terminals open in a toolbox pointed at it, checks run on Crucible's
  side, and ending the lab removes the virtual cluster and everything in it. Only a few labs run there at once; when
  it is full you see *Crucible's cluster is full right now (3 labs running). Try again later, or pick a cluster of
  your own.* Some labs run without a virtual cluster and have more room; when those are full you see *Crucible's cluster is
  running as many namespace labs as it allows (8). Try again when one ends.* Try again once someone ends theirs, or pick your own cluster from the list. When Crucible's cluster is
  the only choice, a line under the list says how to add your own: **connect your laptop**, and its clusters show up.
- **A cluster of your own**, through your laptop agent: a kind cluster on your laptop, or a remote one you can use.
  The rest of the list is the contexts in your kubeconfig. The lab installs into its own namespace there, your
  terminals open in a toolbox pointed at it, and ending the lab removes it.

Once a lab on Crucible's cluster is running, the task list on its page has a panel, **What this lab uses**. It says
whether yours is a *vCluster* or a *Namespace* lab, shows CPU and memory as a bar (what your lab has asked for of what
is reserved for it), pods and storage as numbers, how much of Crucible's cluster the reservation is, and, in words,
what the lab is using right now. Where the cluster can't tell, it says *Live use isn't available on this cluster.*

The rest of this section is about a cluster of your own.

The list follows your kubeconfig while the page is open: start the agent, or make a cluster with
`crucible agent cluster up` (remove it later with `crucible agent cluster down`), and it shows up without a reload. If the agent isn't running, **Connect your laptop** says how to start it.
A context you delete drops out of the list, and the lab can't start until you pick another.

On a cluster you didn't make yourself, you need to be able to create namespaces and install into them; a cluster from
`crucible agent cluster up` gives you that. Your login must work without a prompt (run `aws sso login` or the like
first). Whoever runs a shared cluster can find the details in
[Clusters for cluster labs](/docs/admins/clusters-for-cluster-labs).

While it runs, **On your cluster** on the lab page shows each release as Ready, Starting or Failing. Results are
self-reported, as for laptop labs (on Crucible's cluster they are not: the checks run there).

If a lab creates cluster-wide resources, it says so, and you tick a box to go ahead. Some of those (CRDs) may stay
on your cluster afterwards. On Crucible's cluster there is nothing to agree to: they live in your virtual cluster and
go with it.

A lab that ends while your agent isn't running (its time ran out, say) stays on your cluster until the agent connects
again; then it is removed. If you deleted its cluster or its context in the meantime, the agent forgets the lab, and
whatever is left on a cluster you still have (the `lab-<id>` namespace) is yours to delete.

## AWS labs

An AWS lab builds real cloud resources in a shared AWS account, so it costs money. The lab page shows the estimate.

- **How this estimate was worked out**, under the button, lists every resource the lab's Terraform will create, with
  its price per hour from AWS list prices or the lab's own declared price and, where the lab states how much it will use (storage, traffic), that
  usage per hour. The note beside a resource says more: *free* (AWS doesn't charge for it), *declared* (the lab sets
  its price itself) or *usage not stated* (only the hourly part is counted). The estimate is the total per hour times
  the lab's full time.

- If it needs an approval, the button reads **Request approval ($…)**. Your request goes to the training's admins, the
  leaders of the team that owns it, or an admin, depending on the amount, and moves up a tier if nobody answers in time. The page shows who it
  is waiting for. **Withdraw request** cancels it.
- Once it is approved, the lab starts on its own. If it was rejected, the page says who rejected it and why.

## Working on the machine itself

A lab that builds machines (servers, a Windows desktop) lets you reach them without leaving the page.

- **AWS console** in the lab's toolbar, while the lab is running, opens the AWS console in a new tab, signed in for
  this lab only. The sign-in lasts up to an hour (press the button again for a fresh one, at most once a minute) and
  lets you change only your lab's resources; you can still see other resources in the account. For a machine that won't boot, open the instance's **EC2 serial console** page
  there; for a Windows desktop, use **Fleet Manager**. If the button says it can't open the console, the message
  tells you why, such as the lab not running yet.
- In the workspace terminal, with `<id>` the machine's instance id (Terraform's output or the console list it):
  - `aws ssm start-session --target <id>` opens a shell on the machine.
  - `lab-ssh <id>` opens an SSH session; `lab-ssh --direct <id>` connects straight to the machine, for labs that
    offer plain SSH. After the id you can name the user and a command to run instead of a shell:
    `lab-ssh --direct <id> ubuntu true`.
  - `lab-console <id>` opens the serial console, to watch a machine boot or fix one that won't. Leave with Enter,
    then `~.`. A machine allows one serial console connection at a time, so if it says the console is in use, close
    that terminal (**Close <name>** above the terminals) and open a new one — closing it ends the old connection.
    A refresh does not: the terminal keeps its console connection and you come back to the same screen.
  - `aws ec2 get-console-screenshot --instance-id <id>` takes a screenshot of the machine's screen.

  `lab-ssh` and `lab-console` are there when your install uses Crucible's workspace image.

## When you can't start a lab

The lab page says why: labs are paused by an admin, the training only runs labs in certain hours (it tells you when
the next window opens), or a budget would be passed. A lab that would pass a budget cap can still be requested, but
only an admin can approve it.

## Overnight

An AWS lab sleeps when Crucible does (about 19:00). Its machines either hibernate, so they resume exactly where you
left them, or stop, so they restart from their disks; the lab page tells you which. Your workspace keeps its files.
In the morning, open the lab and press **Wake it**. The lab's time keeps running while it sleeps, so a lab that runs
out of time overnight is over; when its training allows more time, **Extend** works on a sleeping lab too. While it wakes, the lab page shows what went wrong if a wake fails, and **End lab** ends it; a wake that
could not finish goes back to sleep within about 20 minutes, and then **Wake it** tries again. While Crucible is going to sleep, no new labs start; they start again in the morning.

A lab on Crucible's cluster can't sleep: the virtual cluster goes when Crucible stops for the night, so the lab ends
then, with everything in it. Start it again in the morning.

## The Labs page

**Labs** in the top bar lists every lab you have started, with its state in words (*Waiting for approval*, *Starting*, *Running*, *Ending*, *Ended*, *Failed to start*, *Rejected*, *Request expired*, *Asleep*, *Waking*), when it started and, while it runs, when it
ends. **Open** takes you back into it.

On a lab's page, while Crucible's cluster is picked (or nothing is yet), a **size panel** first says what the lab's size
means: *It fits right now and starts at once*; *Bigger than a default lab, so an approver decides before it starts* (the
button then reads **Request approval**); *Crucible's cluster has no room for it right now* (try again later, or pick a
cluster of your own); or *Too big for Crucible's cluster* (the button stays off: tell the training's editors, or pick
a cluster of your own). Under it, one row per value: what the lab asks for beside the most one lab may have, with
*Over the limit* on any value past it. Pick a cluster of your own and the panel goes: the size only counts on
Crucible's cluster. Only approvers also see the cluster's room.

## Opening a lab's web app

Some labs run a web app, such as a dashboard, inside your lab. While the lab is running, its page shows an **Open**
button named after the app (*Open argocd*). It opens the app in a new tab, already signed in as you. The sign-in link the
button makes works once, for about a minute, and lets whoever opens it in as you: don't share it.

If the tab does not load, check that `crucible aws connect` is still running if your install is reached that way (the
app is reached through the same tunnel). If the tab says *Open this from your lab's page in Crucible.*, close it and press
the button again on the lab page. The button only shows while the lab is running.
