# Open gaps

Known limits of OBSBackups as it stands, written down so they aren't
rediscovered during a restore. Nothing here is a bug in the current code — each
is a decision that hasn't been made yet.

Status as of 2026-08-15: all three are open.

---

## 1. Media referenced by scenes is not backed up

**What happens.** Scene collections under `basic/scenes/*.json` store *absolute
paths* to the files they use — images, video, overlays, LUTs, fonts, local
files loaded by browser sources. The archive holds the scene definitions but
none of those files.

**Why it matters.** Restoring onto a fresh machine, a rebuilt PC, or a
different user account brings the scenes back with every media source pointing
at a path that doesn't exist. The scenes look intact in the list and are broken
on stream. This is the single largest hole in "backs up OBS".

**Options, cheapest first.**

1. *Report only.* Parse the scene JSON, resolve every referenced path, and list
   the ones that live outside the config directory — with a total byte count —
   at the end of a run. Cheap, non-destructive, tells the user exactly what
   they'd lose. Recommended first step.
2. *Report + manifest.* Same, but write the list into the archive as
   `media-manifest.txt` so a restore has a checklist.
3. *Archive the media too.* Behind a flag (`-media`), since it can be enormous
   and may pull in gigabytes of video. Needs a decision on how to store paths
   so a restore can rewrite them for the new machine.

**Open question.** Whether the media should ever go in the same zip as the
config, or belong in a separate archive with its own retention.

---

## 2. Plugins are not backed up

**What happens.** Plugins install outside the config directory — into the OBS
program folder (`obs-plugins\64bit` and `data\obs-plugins`), not
`%APPDATA%\obs-studio`. The archive contains a plugin's *settings* (under
`plugin_config`) but never the plugin itself.

**Why it matters.** A restored scene collection that uses a plugin source won't
load that source until the plugin is reinstalled by hand, at a compatible
version. The failure is quiet — the source just doesn't appear.

**Options.**

1. *Detect and list.* Enumerate installed plugins and record their names and
   versions in the archive, so a restore has something to work from. Doesn't
   require touching the program folder beyond reading it.
2. *Archive the binaries.* Possible, but reinstalling files into
   `C:\Program Files` needs elevation, and plugin builds are tied to the OBS
   version — a restore onto a different OBS release could be worse than no
   restore. Not recommended without a version check.

**Open question.** Whether backing up plugin binaries is in scope at all, or
whether a documented list is the right stopping point.

---

## 3. Archives contain the stream key

**What happens.** `basic/profiles/*/service.json` holds the stream key for each
configured service. It is in the archive, because it has to be for the restore
to be useful.

**Why it matters.** The previous program ran from
`C:\Users\Docker\Desktop\Shared`. Anything written to a shared, synced, or
cloud-backed folder takes the stream key with it. Whoever has the key can
stream to the channel.

**Options.**

1. *Warn.* Note it in the run output when the output directory looks shared or
   synced. Heuristic and easy to get wrong.
2. *Redact behind a flag.* `-no-secrets` omits `service.json`, producing an
   archive that is safe to store anywhere but needs the stream key re-entered
   on restore.
3. *Document only.* Leave the behaviour as is and make the README say plainly
   what the archive contains. Currently what happens.

**Open question.** Whether the default should stay "complete backup" or become
"safe to store anywhere".

---

## Related, not yet built

- **`-restore <zip>`** — no restore path exists; restoring is currently a
  manual unzip over `%APPDATA%`. A real restore mode would need to close OBS
  first, back up what it is about to overwrite, and handle the portable case.
