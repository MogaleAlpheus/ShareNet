# Agent Rules

## Temporary file hygiene (browser automation)

`/tmp` is a **RAM disk (tmpfs)** on this machine. Browser-automation profiles and
throwaway probe scripts left in `/tmp` consume RAM and can freeze the system.
Every agent must clean up after itself.

- Launch headless Chrome / Chromium / Playwright / Puppeteer with a **unique**
  profile dir created via `mktemp -d`, and always remove it when the run ends —
  including on error or signal:

  ```sh
  profile=$(mktemp -d)
  trap 'rm -rf "$profile"' EXIT INT TERM
  google-chrome --headless=new --user-data-dir="$profile" ...
  ```

- Put throwaway probe/test scripts in `$TMPDIR` and delete them when done.
- Never leave behind `/tmp/cdp-*`, `/tmp/chrome-*`,
  `/tmp/.freebuff-tmp-probe-*`, or `/tmp/probe-*.mjs`.
- If state must persist, use `/var/tmp/<tool>/` or `~/.cache/<tool>/` instead of
  `/tmp`.
- Before you finish a task, delete every temp file and process you created.
