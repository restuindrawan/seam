# Seam

One keyboard and mouse for a Mac and a Windows PC, over the local network. Made
for one ultrawide in split-screen (PBP) mode: Mac on the left, PC on the right.
Push the pointer past the middle of the monitor and it carries on into the other
computer at the same height. Copy and paste work across too.

Nothing has to be plugged in anywhere else. Use the Mac's keyboard and mouse, or
the PC's.

## Set up

Both computers have to be on the same network and run the same version of Seam.

**Mac** (macOS 14 or later, Apple silicon)

1. Put `Seam.app` in Applications and open it.
2. Allow it under System Settings → Privacy & Security → Accessibility. Also
   allow local network access if asked; that is how the PC finds the Mac.

**PC** (Windows 10 or later)

1. Put `seam.exe` in a folder of its own, for example `C:\Users\you\Seam`, and
   open it. Windows may warn about an unknown publisher: choose **More info**,
   then **Run anyway**.
2. Seam's window opens. When you close it, Seam stays next to the clock. Windows
   hides new icons behind the **^**; drag it out to keep it in view.

The PC finds the Mac by itself and both show the same six digits. If they match,
click **Allow** on the Mac and **Connect** on the PC. They remember each other.

If the PC does not find the Mac, enter the Mac's IP address in Seam's window on
the PC, under **Address of the Mac**.

## Using it

Click Seam in the Mac's menu bar, or its icon next to the clock on the PC, to:

- **choose whose keyboard and mouse to use**, the Mac's or the PC's
- **keep a device to its own computer.** On the Mac you can turn off sharing for
  each keyboard and mouse. On the PC you can do it for each mouse; Windows does
  not say which keyboard a key was pressed on, so keyboards follow the pointer.
- turn the shared clipboard on or off

Seam Settings on the Mac and the window on the PC also have the pointer and
scrolling speeds, starting Seam by itself, and the paired computers. What ⌘, ⌥
and ⌃ do in Windows is set on the Mac. To pair another PC, choose **Connect a
PC…** under Computers on the Mac. A PC that already has a Mac also has to choose
**Use another Mac**.

On the PC, a right click on the icon changes whose keyboard and mouse to use
without opening the window.

| On a Mac keyboard | In Windows |
| --- | --- |
| ⌘ | Ctrl (so ⌘C, ⌘V, ⌘Z work as usual) |
| ⌥ | Alt (⌥Tab switches windows) |
| ⌃ | Windows key |
| F13 | Print Screen |

A PC keyboard works the other way round on the Mac: Ctrl is ⌘, and so on.

⌃⌥⌘→ and ⌃⌥⌘← (Ctrl+Alt+Win and an arrow on a PC keyboard) switch without the
mouse. They also bring the pointer back if anything seems stuck. If the
connection drops, it comes back by itself within about four seconds. The pointer
does not cross while a button is held down.

While you are on the Mac, the PC shows no pointer. It appears again as soon as
you come back or move the PC's own mouse.

## Copy and paste

Text and images copied on one computer can be pasted on the other straight away,
in both directions. Formatting is not kept, and the limit is 32 MB.

macOS may ask whether Seam can read the clipboard the first time you copy
something. If Seam then says that it is not allowed to paste, open Seam Settings
and follow the button there; until you do, only copies from the PC to the Mac come through.

These are never shared:

- files copied in Finder or Explorer
- copies that an app marks as private, which most password managers do
- on the Mac, things copied on your iPhone or iPad
- anything copied before Seam started

Everything else you copy is sent as soon as you copy it, not when you paste.
Windows keeps it in its clipboard history if you have that switched on.

## Task Manager, permission prompts and the lock screen

Sharing stops at these, and at everything else that runs as administrator, until
you turn on **Control apps that run as administrator** in Seam's window on the
PC. Windows asks for permission once; answer with the PC's own mouse or keyboard.
From then on, whoever uses the Mac can also answer such prompts on the PC.

Seam then copies itself to `C:\Program Files\Seam` and starts from there, through
a task named Seam in Task Scheduler. Permission prompts and the lock screen are
open only to Windows' own system account, so a service named SeamInput starts a
helper with that account. It does nothing but repeat the Mac's input, and ends
when Seam does. The lock screen works while you are signed in, not after the PC
has just started.

To update, quit Seam and open the new `seam.exe`; Windows asks once more. Turning
the switch off removes the task and the service. You can then delete the folder.

## Limits

- Windows keeps programs that run as administrator, its permission prompts and
  the lock screen out of reach of other programs. To control those too, see
  above. Signing in after the PC has started, and Ctrl+Alt+Del, stay out of reach
  either way, so keep a keyboard or mouse at the PC.
- While a password field is active on the Mac, macOS keeps the keyboard there.
  The menu bar icon turns into a warning; click somewhere else on the Mac.
- Volume, brightness and other media keys on a Mac keyboard always act on the Mac.
- Files cannot be copied across.
- Seam is not signed with an Apple developer certificate, so macOS forgets its
  permission after every update. Remove Seam from the Accessibility list and add
  it again.

## Security

Everything sent is encrypted (X25519 key exchange, AES-256-GCM). Pairing gives
the two computers a shared key, and only paired computers can connect. The six
digits are there so that nobody on the network can sit in between: compare them.
A Mac that has a PC only accepts another one for five minutes after you choose
**Connect a PC…**.

While the two are connected, whatever you type for the other computer and
whatever you copy goes to it. The settings files contain the keys, so do not
share them:

- Mac: `~/Library/Application Support/Seam/config.json`
- PC: `%AppData%\Seam\config.json`

Logs are in `~/Library/Logs/Seam.log` and `%AppData%\Seam\seam.log`. They never
contain what you type or copy.

## Development

- `make` builds both apps on a Mac with Xcode 26 or later and Go 1.27 or later.
- `make test` runs the tests. The ones that need Windows run on GitHub, where they
  use the finished app with a real mouse pointer and keep pictures of it.
- `go run ./cmd/seam-sim -as pc -dir /tmp/sim -yes` plays the other computer and
  prints the input it gets. Quit the real one first.

| Folder | What is in it |
| --- | --- |
| `internal/core` | when the pointer crosses, and the key map |
| `internal/link` | finding, pairing and the encrypted connection |
| `internal/clip` | clipboard syncing and conversion |
| `internal/engine` | what both apps share: the above, connected, and settings |
| `cmd/seam-mac`, `app` | the Mac app: input in Go and Objective-C, interface in Swift |
| `cmd/seam-win` | the Windows app; `view.html` is its window |

The window on the PC is drawn by WebView2, the browser engine that is part of
Windows 11. It is a process of its own that only exists while the window is open,
so that trouble there cannot stop the keyboard and mouse. If a PC does not have
WebView2, the menu of the icon has the settings instead.

## License

[MIT](LICENSE). The Windows app includes other people's work, see
[THIRD_PARTY_LICENSES.md](THIRD_PARTY_LICENSES.md).
