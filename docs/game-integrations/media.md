---
title: Attach media to game events
description: Attach screenshots and video clips to a game event through the Spark socket.
---

[Publish an event](/Campfire/game-integrations/publishing/#events) first.
Once Spark returns `202`, upload the attachment through the same socket.
The example uses the event ID `announcement-unique-id`. Replace it with
your own ID and run the request inside the game container.

## Screenshots and clips

```sh
curl --unix-socket "$CAMPFIRE_GAME_SOCKET" \
  --request PUT --include --max-time 125 \
  --header 'Content-Type: image/png' \
  --header 'X-Campfire-Media-Name: world.png' \
  --data-binary @world.png \
  http://spark/v1/events/announcement-unique-id/media/screenshot-1
```

Use the **producer event ID**, URL-encoded as one path segment, and a stable
attachment ID. Encode each segment separately. Send raw bytes, not multipart,
base64, or JSON. Set `Content-Length` when known; streamed bodies have the same
limits.

| Item                              | Requirement or limit                                                                                           |
| --------------------------------- | -------------------------------------------------------------------------------------------------------------- |
| Attachment ID                     | 1–64 ASCII letters, digits, underscores, or hyphens                                                            |
| `X-Campfire-Media-Name`           | Filename, 1–128 UTF-8 bytes; no path separators or control characters                                          |
| `Content-Type`                    | Exactly `image/png`, `image/jpeg`, `video/mp4`, or `video/webm`, without parameters; must match file signature |
| Image dimensions                  | Valid image header, at most 40 million pixels                                                                  |
| Single attachment                 | 25 MiB                                                                                                         |
| Attachments per event             | 4                                                                                                              |
| Retained media per server / panel | 250 MiB / 1 GiB                                                                                                |
| Concurrent uploads                | 2 per Spark and 2 across Campfire                                                                              |
| Upload deadline                   | 2 minutes                                                                                                      |

Clips are stored without transcoding; playback depends on browser codec support.
Media is streamed to Campfire using Spark's identity and is not queued locally.
`204` confirms committed metadata and bytes. Retry a lost response with the same
attachment ID, name, MIME type, and bytes; identical retries succeed without
adding another attachment, while changed content returns `409`.

The event's `202` can precede arrival at Campfire. Media returns `409` with
`Retry-After: 5` until the event is retained. Keep the file for retry, subject to a
bounded retry budget. See [error handling](/Campfire/game-integrations/api/#request-limits-and-responses) for other
responses. Failed ingestion exposes no partial attachment.

Attachments expire with their parent event. Deletion releases logical quota but
does not guarantee immediate shrinking of database files; database/WAL space and
backups can exceed the logical media budget. Discord destinations can forward
attachments, subject to [Discord delivery limits](/Campfire/discord/#game-screenshots-and-clips).

To retrieve the saved attachment through the panel, use the
[retained media endpoint](/Campfire/game-integrations/api/#retained-media).
