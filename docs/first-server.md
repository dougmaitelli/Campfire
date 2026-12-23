---
title: Your first server
description: Create, install, and start a game server, then connect to it as a player.
---

## Before you begin

- **Administrators:** [install the panel](/Campfire/getting-started/) and
  [enroll a Spark](/Campfire/spark-agent/). Check that the Spark is connected.
  You can [allocate host ports](/Campfire/spark-agent/#capacity-and-networking)
  in advance or add eligible ports during creation.
- **Other server creators:** ask an administrator for
  [creation access on the Spark](/Campfire/authentication/#creating-servers-and-granting-access),
  an imported Ember for your game, and available host ports. Then
  [skip to server creation](#2-create-the-server).

## 1. Import a game definition

Only an administrator can import an Ember. If your game is already listed in
**Embers**, reuse that definition and continue to step 2.

1. Open **Embers → Browse official catalog**, select a game, and choose
   **Review definition**. Alternatively, use **Import Ember** for a
   [native Ember or supported Pterodactyl/Pelican Egg](/Campfire/embers/#import-a-definition).
2. Check the image, installer, variables, and compatibility notes. Resolve
   blocking errors, acknowledge any warnings, then choose **Import Ember**.

Importing saves the definition. It does not install the game.

## 2. Create the server

Open **Servers → Create server**.

1. Under **General**, name the server and choose its Ember, Spark, and image.
   If **Startup command** appears, select the option for your game. Leave
   **Startup command text** unchanged unless you need a custom override.
2. Configure the game settings in **Variables** if that step appears.
3. Under **Resources & ports**, assign CPU, memory, and disk. Map each game
   port you need to an available host port with the same protocol. Remove
   unused [port mappings](/Campfire/servers/#port-mappings) rather than leaving
   rows incomplete. Allow the mapped host ports through the Spark host's firewall.
   Administrators can choose **Add to Spark on create** when offered to allocate
   the same port number and protocol declared by the Ember. Check the bind IP:
   choices come from existing allocations, or `0.0.0.0` (all IPv4 interfaces)
   if there are none. For a different bind IP, configure the allocation on the
   Spark first.
4. You can leave **Backups** and **Access** unchanged for now.
5. Under **Review**, check the settings and choose **Create server**.

## 3. Install and start

In **Servers**, open the new server, choose **Install**, and follow the output
in the [console](/Campfire/servers/#console).
When installation finishes, choose **Start**. Wait for the game to report that
it is ready for players; a running process does not always mean startup has finished.

If installation or startup fails, check the console output and review the
Ember's requirements and variable values before retrying.

## 4. Connect to the game

Use the Spark's reachable game address and the server's assigned **host port**
in your game client, following the connection method supported by that game.
The panel's browser URL is not the game connection address.

If you cannot connect, confirm that the game is ready in the console, the host
port mapping is correct, and the host firewall and any router port forwarding
allow the game's required ports and protocols.

## Next steps

- [Create backups](/Campfire/server-backups/) before making important changes.
- [Share access](/Campfire/authentication/#roles-and-server-membership) with other users.
- [Schedule recurring actions](/Campfire/schedules/).
- [Edit configuration and apply Ember updates](/Campfire/servers/).
- [Copy or transfer a server](/Campfire/server-transfers/) when you need another instance or host.
