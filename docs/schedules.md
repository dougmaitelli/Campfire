---
title: Schedules
description: Automate recurring server actions and inspect their execution history.
---

Schedules are actions you create to run later. Use **Schedules** to configure
recurring work and inspect previous scheduled executions. Starting a server or
creating a backup directly from its controls does not create a schedule.

## Create a schedule

1. Choose the server and action you want to automate.
2. Choose a one-time execution or set a recurring cron expression and time zone,
   and complete the action-specific options.
3. Enable the schedule and save it. Review the next execution time.

Use a named time zone that matches your intended local time. Account for daylight
saving changes when choosing a time, or use UTC for a fixed reference.

**Who runs the schedule?** Creating or editing a schedule, or changing its
enabled state, makes your account responsible for future automatic runs.
If you use an API token, the schedule retains that token's scope limit.
Campfire rechecks the account's current access before dispatch. **Run now**
uses the requester's access for that attempt without changing the owner.

### When a run is due

The panel must be running to dispatch scheduled work. For server actions,
a disconnected Spark and a stopped game have different effects:

- **Spark offline:** The schedule stays pending until the Spark reconnects.
  If several recurring times pass, Campfire makes **one catch-up attempt**,
  not one per missed time. A one-time schedule also waits for reconnection.
  **Run now** does not wait: an offline attempt fails and consumes a one-time
  schedule. Wait for the Spark to reconnect before triggering it manually.
- **Game stopped or still starting:** With **Only run when the server is running**
  selected, Campfire records **Skipped** if the game is not running and ready
  at the time of the attempt. It does not retry when the game becomes ready.
  Without this option, the action's normal requirements still apply.

**Run now** starts an immediate attempt. For a **one-time schedule**, this
uses up the scheduled run and disables the schedule, even if the attempt fails
or is skipped. It will not run again at the original time. Running a recurring
schedule early leaves its next scheduled time in place.

### Server actions

Console-command schedules also require the Ember to support
[console commands](/Campfire/ember-schema/#interactive-console-commands). Unsupported
command schedules cannot be saved or enabled. If support is disabled after a
schedule is created, its next attempted execution fails with **This game does not
support console commands.** No command is sent to Spark.

Stored command text is write-only. When editing a command schedule, leave the
command blank to keep it or enter a replacement.

For backup schedules, choose **Full server** or **Save data only**, and optionally
**Stop server during backup**. See [backup types](/Campfire/server-backups/#choose-a-backup-type)
and [scheduled backup behavior](/Campfire/server-backups/#scheduled-backups)
for save-data requirements, consistency, and stop/restart handling. If an Ember's
save-data declarations are removed, a save-data schedule fails rather than
silently switching to a full backup.

### Cron syntax

Recurring schedules use five fields, with no seconds field:

```text
minute  hour  day-of-month  month  day-of-week
0–59    0–23  1–31          1–12   0–6 (Sunday = 0)
```

Use `*` for every value, commas for lists, hyphens for ranges, and `/` for steps.
Month and weekday names such as `JAN` and `MON` are also accepted. Choose the time
zone separately; do not put it inside the expression. Shortcuts such as `@daily`
and six-field expressions are not supported.

| Expression         | Runs                                         |
| ------------------ | -------------------------------------------- |
| `0 4 * * *`        | Every day at 04:00 in the selected time zone |
| `*/30 * * * *`     | Every hour at minutes 00 and 30              |
| `0 18 * * MON-FRI` | Weekdays at 18:00 in the selected time zone  |

When both day-of-month and day-of-week are restricted, either can match. Use `*`
for the day field you do not intend to restrict. Review the displayed next run
after saving, especially for times affected by daylight saving changes.

## Plugin actions

Use your own administrator session. API tokens, **View as**, and server-level
schedule permissions alone cannot manage or view plugin schedules.

1. [Enable the plugin](/Campfire/plugins/) and assign it to a server.
2. In **Schedules**, select that server and **Run plugin**. Choose the plugin
   and a supported action. A plugin can suggest a cron expression; you decide
   whether to use it.
3. Choose a one-time execution or a recurrence and time zone. Save the schedule
   and review the next run.

Actions run on the panel even when Spark is offline. They cannot use **Only run
when the server is running**. Campfire queues at most one active execution per
schedule and skips over missed intervals after downtime. If the plugin queue is
full, that occurrence is marked skipped. Review the execution history and the
plugin's **Activity** for results. Match the `action:…` identifier in both
histories. Retrying an eligible failure in plugin activity does not rewrite
the schedule's original outcome. Campfire does not replay runs that may
already have made a change.

**Run now** requires the action to support manual invocation. The requesting
administrator starts the plugin run, not the schedule owner. For both **Run now**
and scheduled runs, Campfire authorizes and records any resulting
[power operation or backup](/Campfire/plugins/#server-actions) under the account
of the administrator who approved the plugin.

Pausing or deleting a schedule stops future occurrences, not work already queued.
Disable the plugin to cancel pending work. Requests already sent may still arrive.

If the owner loses administrator access, a due run cannot execute. Disabling
the plugin, automatic suspension or removing the server assignment pauses
affected schedules. Restore access before enabling them again. After a package
change, review and save the action against the approved version before resuming.

## Check the result

Open a schedule to review its settings, past runs, and any reported errors.
`server.schedules.read` allows inspection and requires `server.operate`. Editing requires
`server.schedules.manage` and the permission for the scheduled action, such as
`server.operate` for a restart or `server.backups.create` for a backup.

Check the current server state before repeating an operation:

- **Run now** uses the schedule's current settings.
- **Retry** repeats a failed or interrupted start, stop, restart, kill, backup
  or install. It keeps the original running condition, backup type and stop
  option, even after edits. A backup retry can still stop the game. Commands
  and skipped runs cannot be retried.

Both create a new manual attempt with its own run ID. Automatic runs appear
as scheduled. **Run now** and retries of scheduled work require
`server.schedules.run` and permission for the action.
