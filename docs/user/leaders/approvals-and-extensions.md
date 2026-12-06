---
title: Approvals and extensions
roles: [approver, leader]
covers: [route:/approvals]
order: 30
---
# Approvals and extensions

**Approvals** shows in the top bar when you can approve labs: as a training's admin, a team leader or a Crucible admin.

## Who decides what

Every lab request is routed by its estimate, using the tiers your admins set:

- **Auto**: laptop and cluster labs always start at once (they cost nothing in Crucible). AWS labs never do.
- **Approver**: up to tier 1, the training's admins decide.
- **Leader**: up to tier 2, the leaders of the team that owns the training.
- **Admin**: anything above, and anything that would pass a budget cap.

Someone higher can always decide a cheaper request. Nobody approves their own. A trainee whose lab failed to start
can ask again within the hour without a new approval.

## The queue

Each request shows who asked, the estimate and how it was worked out, who it is waiting for, the owning team's and the
training's spend this month, the training's schedule, and the trainee's recent labs. A lab on Crucible's cluster reads *Free: runs on Crucible's cluster* as its estimate and shows a **size panel**. It
opens with what decides it: *Bigger than a default lab: it needs your approval* (the default of the lab's own kind), and *No room right now* when approving
now would only make it fail to start (the trainee can start it again within an hour without asking). Then one row per
value (CPU and memory reserved and limited, pods, storage): what it asks for beside the most one lab may have, with
*Over the limit* on any value past it. Last, the room: what the lab reserves against what is free now, then CPU and
memory reserved by labs, by Crucible, by the system, and free, each a captioned meter with "x of y", plus how many
hosted labs are running. Add a note if you like, then
**Approve** or **Reject**. An approved lab starts at once; the trainee gets an email either way. A lab on Crucible's
cluster takes one of its few slots only once you approve it: when they are all taken, Approve says *Crucible's cluster
is full right now (3 labs running). Approve it again when a lab ends.* and the request waits. Namespace labs are counted apart, so
a full set of virtual-cluster labs does not block them (and the reverse); their message names the namespace cap.

Below the queue, **Labs on Crucible's cluster** lists every hosted lab running there: the lab, who runs it, its kind
(*vCluster* or *Namespace*), what it reserves, and what it uses now (*not available* when the cluster has no metrics;
*unknown* when the reservation can't be read). Only people who may approve hosted labs see it, and only on installs that
offer Crucible's cluster. The room count in a
request's size panel follows the request's kind: namespace labs against the namespace cap, the others against the hosted cap.

You can't approve while labs are paused or the training's schedule window is closed.

## Escalation

If nobody decides in time (the escalation hours, counted inside the schedule), the request moves up a tier and the
next people hear about it. If even the admins don't answer, it expires.

## Extensions

When a longer lab would cost enough to need a higher tier, the trainee's extension request lands here too, marked
**Extension:**, with the end time asked for. The same rules decide who may approve it. The lab keeps running while it
waits.
