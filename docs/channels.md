# channels

Read when: listing, joining, leaving, inspecting, or sending to WhatsApp Channels.

`wacli channels` manages WhatsApp Channels, which `whatsmeow` calls newsletters. Commands use live WhatsApp APIs and require authentication. Commands that update WhatsApp or the local chat cache require writable mode.

## Commands

```bash
wacli channels list
wacli channels info --jid CHANNEL_JID
wacli channels join --invite LINK_OR_CODE
wacli channels leave --jid CHANNEL_JID
```

## Notes

- Channel JIDs use the `...@newsletter` server.
- `channels list` fetches subscribed channels live and updates local chat rows with kind `newsletter`.
- `channels info` fetches one joined channel live and updates the local chat row.
- `channels join` accepts a full `https://whatsapp.com/channel/...` link or just the invite code.
- `channels leave` unfollows the channel on WhatsApp.
- `sync --refresh-channels` refreshes subscribed channel names and each channel's own mute state into the local chat cache.
- With `sync --follow --refresh-channels` the refresh runs again after every reconnect, so a mute change made while the connection was down is picked up. A failed refresh emits the `refresh_channels_failed` warning and is retried every 60 seconds until it succeeds or the connection drops; a reconnect starts a new refresh. There is no other periodic refresh, and refreshes never overlap or hold up sync.
- While `sync` is connected, a mute change made on another device updates the channel's local mute state as it happens.
- `chats show --jid CHANNEL_JID --json` and `chats list --json` report the owner's mute as `channel_muted`: `true` when muted, `false` when not, and `null` until WhatsApp has told this store. It is never merged into `muted_until`, and without `sync` running it is only as fresh as the last refresh or mute change seen.
- `send text --to ...@newsletter` can send to channels when the authenticated account has permission.
- `send file --to ...@newsletter` uses WhatsApp's unencrypted newsletter media upload path and requires channel posting permission.
- Quoted file replies and `--ptt` voice-note mode are not supported for channels.

## Examples

```bash
wacli channels list
wacli channels info --jid 123456789012345@newsletter
wacli channels join --invite https://whatsapp.com/channel/AbCdEfGhIjK
wacli channels leave --jid 123456789012345@newsletter
wacli send text --to 123456789012345@newsletter --message "Hello channel"
wacli send file --to 123456789012345@newsletter --file ./image.png --caption "Update"
```
