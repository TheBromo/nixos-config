---
name: gh-upload-image
description: Upload local images or videos to a GitHub pull request or issue with the gh CLI. Use when asked to attach screenshots, recordings, test results, or before and after images to a description or comment.
allowed-tools: Bash(gh:*), Bash(cp:*), Bash(rm:*), Read, Glob
license: MIT
---

# Upload images to GitHub

Use the `--attach` flag of the GitHub CLI to upload images and videos. It works
with the `create`, `edit`, and `comment` subcommands of both `gh pr` and
`gh issue`. The examples below use pull requests. If `gh` does not recognize the
flag, ask the user to update it.

Pass `<file>` or `<file>#<alt text>`. Repeat the flag to attach up to 50 files,
each of them once. Only images and videos are accepted, so files such as `.zip`
or `.log` will not work.

Before uploading, check each file for secrets and private details.

## Add an image to a description

```bash
gh pr edit <pr> --attach './screenshot.png#Login error state'
```

Without `--body`, `gh` keeps the existing description and adds the image at the
end.

If the pull request does not exist yet, attach the image while creating it:

```bash
gh pr create --title '...' --body '...' --attach './screenshot.png#Login error state'
```

## Add an image to a comment

```bash
gh pr comment <pr> --body '<comment>' --attach './result.png#Test run summary'
```

`gh` adds the image below the text. Follow the `leaving-pr-comments` skill when you
write the comment.

## Choose where images appear

To place an image yourself, reference its local path in the body. `gh` replaces
that path with the uploaded URL and uses the alt text from the Markdown. The path
in the body must match the path passed to `--attach`.

This example adds a comparison table to an existing description:

```bash
gh pr edit <pr> --body "$(gh pr view <pr> --json body -q .body)

## Screenshots

| Before | After |
| --- | --- |
| ![before](./before.png) | ![after](./after.png) |" \
  --attach ./before.png --attach ./after.png
```

`--body` replaces the whole description, so the command reads the current one and
includes it. The same approach works for comments, which have no existing body to
preserve.

## Attach a video

Attach `.mp4` and `.mov` files the same way. GitHub shows them in a video player.
Videos have no alt text, so leave out the `#<alt text>` suffix.

## Avoid common problems

- **Duplicate images:** Running the same command again adds the images again. To
  replace an image, remove its old URL from the body in the same command that
  attaches the new file.
- **Special characters in filenames:** `gh` treats `#` as the start of the alt
  text. Some screenshot tools, such as CleanShot X, also put unusual Unicode
  spaces in filenames. In both cases, copy the file to a simple name, attach the
  copy, and delete the copy afterwards.
- **Partial uploads:** If some files fail, `gh` still saves the ones that worked
  and prints the URL, but exits with an error. Read the output and report which
  files failed.

## Verify the result

Count the attachments in the description:

```bash
gh pr view <pr> --json body -q .body | grep -o 'user-attachments/assets' | wc -l
```

Compare the count with the number of attachments you expect, including any that
were already there. For a comment, open the URL that `gh` printed or read the
comment back with `gh pr view <pr> --json comments`.
