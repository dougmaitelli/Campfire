---
title: Public status pages
description: Share selected servers' availability without requiring visitors to sign in.
---

Status pages let you share server availability with your community. Only
administrators can manage pages; anyone with a page's URL can view it without
signing in.

## What visitors can see

**Before you publish**, open each server's **Console** while it's online.
Choose **Show details** if available:
[secondary readings](/Campfire/game-integrations/publishing/#secondary-state-fields)
are public too. Anyone can share the URL, and removing a page cannot recall
information visitors have already seen or saved.

Visitors can see the page title, the public names of the selected servers, their
current availability, 24-hour availability history, and when they were last
checked. Each server also shares its game artwork, configured or inherited
[public game address](/Campfire/servers/#public-game-address), and **all available
integration state fields**, including player lists, player counts, and the current
map when reported. Copying an address does not append port allocations.

Visitors cannot use the page to manage servers or view their configuration,
port allocations, resource usage, or logs.

## Create and share a page

1. In **Status pages**, choose **Create status page** and enter a title and
   unique URL slug. The slug forms the last part of the address: `/status/<slug>`.
2. Add the servers you want to share. Review their order and public names,
   which are independent of their names in the panel.
3. Choose **Create public page**. The page becomes public immediately.
4. Open the public URL to check what visitors can see, then share it.

You can create up to 100 pages, each listing up to 50 servers.

## Publish a live Discord card

Edit the status page, enable **Publish a live Discord card**, and choose a
channel from the panel's [Discord connection](/Campfire/discord/). The preview
uses the draft title and public server names in their selected order. Saving
publishes one Discord message with the page title, public server names, and
each server's availability (online, offline, or unknown). Unlike the web page,
the card omits game addresses, integration fields, artwork, and history.
Campfire edits that message as availability or page settings change.

Use the page settings to check publishing status or retry a failed delivery. Changing
channels moves the card. Turning publishing off or deleting the page requests
removal of the Discord message. The public web page remains available when only
Discord publishing is turned off.

Deleting the page revokes its public URL immediately. If Discord cannot remove
the message, open **Integrations** and find the page under **Discord cards awaiting
removal**. Restore bot access to the channel and retry removal.

## Edit or remove a page

In **Status pages**, edit the title, URL slug, servers, public names, or order.
Saved changes become public immediately. Changing
the slug breaks the previous URL, so share the new address with your visitors.

Remove a server from the selection to stop listing it on that page. This does not
stop or delete the server. Deleting a server from Campfire also removes it from
status pages.

To revoke the public URL, choose **Delete** for the page and confirm. This
does not delete any servers.

## Understand the statuses

- **Online:** the server reports that it is running and ready.
- **Offline:** the server is not ready to serve players, for example because it
  is stopped, starting, or installing.
- **Unknown:** Campfire cannot confirm the server's current availability.

Pages update automatically. If an update fails or the information becomes too
old, availability changes to **Unknown** rather than continuing to show an old
status. Integration readings also stop displaying when they become too old;
refreshing the page does not make an old reading current again.

**Online** does not guarantee that players can connect from the internet. Status
pages also depend on the Campfire panel being reachable; they cannot report an
outage if the panel itself is unavailable.

## Availability history

Availability history covers the last 24 hours in 15-minute intervals. Green
means online and ready, red means offline or not ready, and yellow means
unknown. Mixed intervals show the proportion of time in each state. The graph
description includes coverage percentages and the history's end time.

Campfire records availability every three seconds, independently of resource
sampling and page visits. Only completed five-minute intervals count, so history
can lag live status by up to five minutes. Availability uses the resource
history retention setting (30 days by default). You can check the same history
in [Console](/Campfire/servers/#console) without publishing a status page.

Data predating availability collection, missed observations, disconnected
Sparks, and panel downtime remain unknown; older CPU readings are not treated
as proof of uptime. These are panel-observed availability estimates, not an
external connectivity check or an SLA calculation. History stays anchored to
its recorded time if a page refresh fails.
