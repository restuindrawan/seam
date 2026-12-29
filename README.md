# Seam

Share the Mac's keyboard and mouse with a Windows PC over the local network.
Made for one ultrawide in split-screen (PBP) mode: Mac on the left, PC on the
right. Push the pointer past the middle of the monitor and it carries on into
Windows at the same height; push back left and you are on the Mac again.

The keyboard and mouse stay connected to the Mac.

## Set up

**Mac**

1. `make`, then move `dist/Seam.app` to Applications and open it.
2. Allow it under System Settings → Privacy & Security → Accessibility.
   Also allow local network access if asked; that is how the PC finds the Mac.
3. Click Seam in the menu bar and note the pairing code.

**PC** (same network)

1. Copy `dist/seam.exe` over. One way: run `python3 -m http.server -d dist 8000`
   on the Mac, then in a terminal on the PC:
   `curl.exe -O http://MAC-IP:8000/seam.exe`. Stop the server afterwards.
2. Run `seam.exe` and type the pairing code. It is remembered.

If the PC does not find the Mac, give it the address: `seam.exe -mac MAC-IP`.
This is also remembered.

**Start automatically**

- Mac: System Settings → General → Login Items → add Seam.
- PC: Win+R, `shell:startup`, and put a shortcut to `seam.exe` in that folder.

## Using it

| On the Mac keyboard | In Windows |
| --- | --- |
| ⌘ | Ctrl (so ⌘C, ⌘V, ⌘Z work as usual) |
| ⌥ | Alt (⌥Tab switches windows) |
| ⌃ | Windows key |
| F13 | Print Screen |

⌃⌥⌘→ and ⌃⌥⌘← switch without the mouse. ⌃⌥⌘← also gets you back if anything
seems stuck. If the connection drops, the Mac takes the pointer back within
about four seconds. The pointer does not cross while a button is held down.

## Copy and paste

Text and images copied on one computer can be pasted on the other straight away,
in both directions. Formatting is not kept, and the limit is 32 MB.

macOS may ask whether Seam can read the clipboard the first time you copy
something. If the Seam menu then shows **Allow Copying to the PC…**, click it and
set Seam to allow; until you do, only copies from the PC to the Mac come through.

These are never shared:

- files copied in Finder or Explorer
- copies that an app marks as private, which most password managers do
- on the Mac, things copied on your iPhone or iPad
- anything copied before Seam started

Everything else you copy is sent as soon as you copy it, not when you paste.
Windows keeps it in its clipboard history if you have that switched on.

## Settings

Mac settings are in `~/Library/Application Support/Seam/config.json`; restart
Seam after editing.

| Setting | Default | Meaning |
| --- | --- | --- |
| `pointer_speed` | 1 | Pointer speed on the PC |
| `scroll_speed` | 1 | Scroll speed on the PC; negative reverses it |
| `command_key`, `option_key`, `control_key` | `ctrl`, `alt`, `win` | What each key becomes in Windows |
| `share_clipboard` | `true` | Shared copy and paste. `false` on either computer turns it off for both |
| `port` | 47800 | TCP and UDP port; must match on the PC |

PC settings are in `%AppData%\Seam\config.json`.

## Limits

- Windows blocks other programs from controlling windows that run as
  administrator. Run `seam.exe` as administrator if you need that. The lock
  screen and permission prompts stay out of reach either way, so keep some way
  of signing in to the PC.
- While a password field is active on the Mac, macOS keeps the keyboard there.
  The menu bar icon turns into a warning; click somewhere else on the Mac.
- Volume, brightness and other media keys always act on the Mac.
- Files cannot be copied across.
- Rebuilding the app makes macOS forget its permissions. Remove Seam from the
  Accessibility list and add it again.
- Both computers need the same version of Seam. If they differ, the
  `seam.exe` window says so.

## Security

Everything sent is encrypted (X25519 key exchange, AES-256-GCM) and a PC needs
the pairing code to connect. To replace the code, delete `code` from the Mac's
settings and restart Seam. Treat it like a password: anyone who has it and is on
your network can see what you type while the pointer is on the PC, and what you
copy.

## Development

- `make test` runs the tests.
- `go run ./cmd/seam-dry -code CODE` pretends to be the PC and prints the input.
- `internal/core` holds the switching rules and key map, `internal/link` the
  encrypted connection, `internal/clip` clipboard syncing and conversion, `cmd/seam-mac` and `cmd/seam-win` the system-specific parts.
