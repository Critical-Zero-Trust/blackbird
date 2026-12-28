# Screenshots

The pages in this documentation refer to screenshots by the names below. All the pictures in this folder were taken in real Chrome on a disposable macOS virtual machine (a test user name, a test host name and a test page on `127.0.0.1`) by scripted runs of the journeys, with `blackbird hats`. The files named `j1` to `j9` show the journeys of the command line and come from a run on 23 December 2026, on a build earlier than the released one. The four `j18` pictures show the hats page and come from a run of the released source on 28 December 2026. Every check of the pictured journeys, `j1` to `j9` in the first run and `j18` in the second, was proven against a control; this statement covers those journeys only. The pictures of `j1` to `j9` are evidence for the statements in the pages that cite those journeys: one guest set-up, one Chrome version. The PNG files hold the picture data only, with no metadata.

The test page in the `j1` to `j9` pictures has a short test code in its title; that is only the name of the page used in the test, not a feature of hats. Two things in the images are not caused by hats: a red "1" update badge on System Settings in the Dock, and Chrome's own "command line flags manually set" notice on its policy page (`j8-01`).

| Name | What it shows | Used on (besides guide.md) |
|---|---|---|
| `j1-01-launch-command.png` | First hat: the launch command typed in a terminal | quickstart.md |
| `j1-02-durable-window.png` | First hat: the durable hat's window appears in front | quickstart.md |
| `j1-03-wrong-hat-error.png` | First hat, error case: launch with a wrong hat name shows an error and no window | quickstart.md |
| `j2-01-signed-in-page.png` | Using it: the local test page in the durable hat, after signing in | quickstart.md |
| `j2-02-bookmark-added.png` | Using it: the durable hat just after a bookmark was added (Chrome's default folder) | quickstart.md |
| `j3-01-second-hat-window.png` | Second hat: the second hat's window on the same page, with its own theme color. The page reads signed out | quickstart.md |
| `j4-01-throwaway-used.png` | Throwaway hat: the throwaway hat used in the same way as the durable hat | quickstart.md |
| `j4-02-throwaway-relaunch-empty.png` | Throwaway hat: after quit and relaunch. Empty | quickstart.md |
| `j5-01-durable-relaunch-signed-in.png` | Durable hat: after quit and relaunch. Keeps its state | quickstart.md |
| `j6-01-signed-out.png` | Removing things: bookmark deleted, then signed out by the page's logout link | quickstart.md |
| `j6-02-remove-output.png` | Removing a hat's data: the output of `blackbird hats remove everyday --yes`, saved to a file by the test run and shown with `cat` | upgrade-and-uninstall.md |
| `j6-03-relaunch-after-remove.png` | Removing a hat's data: the durable hat's window after the relaunch that follows `blackbird hats remove`. Signed out, no bookmark | upgrade-and-uninstall.md |
| `j7-01-after-upgrade-durable.png` | Upgrade: the durable hat after the upgrade steps | upgrade-and-uninstall.md |
| `j7-02-after-upgrade-separate.png` | Upgrade: the second hat after the upgrade steps. Still separate | upgrade-and-uninstall.md |
| `j8-01-policy-page.png` | Optional policy: the browser's policy page listing the installed policy | policy.md |
| `j8-02-blocked-action.png` | Optional policy: Chrome's password manager settings page with "Offer to save passwords" switched off by the installed policy | policy.md |
| `j9-01-uninstall-output.png` | Uninstall: the output of `blackbird hats uninstall`, saved to a file by the test run and shown with `cat` | upgrade-and-uninstall.md |
| `j9-02-launch-after-uninstall.png` | Uninstall: a launch attempt after uninstall and deleting the configuration, with its message | upgrade-and-uninstall.md |
| `j18-01-hats-page.png` | The hats page: the landing view, one button for each hat, with the "Started for:" line and the local-only sentence | guide.md |
| `j18-02-configuration-view.png` | The hats page: the configuration view | guide.md |
| `j18-03-add-form.png` | The hats page: the add form open | guide.md |
| `j18-04-two-hat-windows.png` | Two hat windows side by side, each with its own colour | guide.md |

The only names that show in the pictures are the test user's name, the test host's name and the test page's title, none of which belongs to a real person or machine.
