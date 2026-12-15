---
name: deploy-mockup
description: Deploy Vite mockups and single-page apps to Google Apps Script with stable URLs per Git branch. Use for Apps Script hosting, clasp deployment setup, Google Workspace branch previews, or maintaining an existing deploy-mockup integration.
---

# Deploy a Vite app to Google Apps Script

Give every Git branch its own web app URL. Run `npm run deploy:gas` on a branch to
deploy it and print its URL.

All branches share one Apps Script project, and each branch has its own deployment.
A deployment points to a saved version of the code that cannot change, so deploying
one branch never affects another.

- The first deployment of a branch creates its URL.
- Later deployments update the code but keep the URL.
- `main` keeps its production URL for as long as its deployment exists.
- With the supplied CI workflow, deleting a branch also archives its deployment.

Installing this skill does not give you permission to deploy. Deploy only when the
user asks, and stay within the project and audience they chose.

## Included files

Copy the files in `scripts/` to the target project's `scripts/` folder and adapt them
to its build tools:

| File | Purpose |
| --- | --- |
| `gas-lib.mjs` | Shared code for branches, clasp commands, locking, and the production record |
| `build-gas.mjs` | Builds the single-page app into `build/gas/` |
| `deploy-gas.mjs` | Deploys the current branch |
| `list-gas.mjs` | Lists deployments and their URLs |
| `cleanup-gas.mjs` | Archives a branch's deployment |
| `setup-gas.mjs` | Creates the Apps Script project once |

The files in `templates/` go to different places:

| File | Destination |
| --- | --- |
| `Code.gs` and `appsscript.json` | The project's `gas/` folder |
| `deploy-gas.yml` | `.github/workflows/` |
| `frame.html` | `build/gas/`, for the local check in step 3 |

[clasp](https://github.com/google/clasp) is Google's command-line tool for Apps
Script.

## Workflow

### 1. Inspect the app

Apps Script serves one HTML page. It does not serve static files, an `/assets` path,
or a `public/` folder. Before you change anything, find everything the app loads from
its own server:

- files in `public/` loaded with `fetch()`, such as data, SVG, or JSON
- favicons
- web workers loaded from URLs
- lazy-loaded routes
- fonts referenced by URL

Bundle each of these into the page or remove it. Files from external CDNs and Google
Fonts still work.

You can often keep development unchanged and bundle a file only in the Apps Script
build:

```ts
const loadSource = (): Promise<string> =>
  import.meta.env.MODE === 'gas'
    ? import('../../public/source.svg?raw').then((m) => m.default)
    : fetch(`${import.meta.env.BASE_URL}source.svg`).then((r) => r.text());
```

### 2. Add the single-file build

Install `vite-plugin-singlefile` and clasp 3 with the project's package manager. With
npm, run:

```bash
npm install --save-dev --save-exact vite-plugin-singlefile @google/clasp@3
```

Update `vite.config.ts` so that these settings apply only in `gas` mode:

```ts
import { viteSingleFile } from 'vite-plugin-singlefile';
export default defineConfig(({ mode }) => ({
  plugins: [/* existing */, ...(mode === 'gas' ? [viteSingleFile({ removeViteModuleLoader: true })] : [])],
  ...(mode === 'gas' ? { publicDir: false as const, build: { outDir: 'build/gas-web', emptyOutDir: true, chunkSizeWarningLimit: 4096 } } : {}),
}));
```

The normal build and development server stay the same. Copy the included files, then add
these scripts to `package.json`:

```json
"build:gas": "node scripts/build-gas.mjs",
"deploy:gas": "node scripts/deploy-gas.mjs",
"deployments:gas": "node scripts/list-gas.mjs",
"cleanup:gas": "node scripts/cleanup-gas.mjs",
"setup:gas": "node scripts/setup-gas.mjs"
```

Add `build` and `.clasprc.json` to `.gitignore`.

`build-gas.mjs` writes three files to `build/gas/`, the folder that clasp uploads:

- `index.html`, without the favicon link
- `Code.gs`, with the page title, branch, commit, and other build details filled in
- `appsscript.json`

`Code.gs` serves the page with `HtmlService.createHtmlOutputFromFile('index')`. Do not
switch to an HtmlService template. Templates run anything inside `<? ?>`, so bundled
content such as `<?xml` would break. `Code.gs` also sets the title and viewport,
because HtmlService ignores the viewport tag in the page.

### 3. Check the build locally

Find problems before you upload, because every deployment uses up a version. Run
`npm run build:gas`, then check `build/gas/index.html`:

- **No local references remain.** Search for `src="/`, `href="/`, and `./assets/`. There
  should be no matches.
- **Bundled files are in the page.** Inlined fonts appear as `data:font/woff2`, and data
  files appear as their content.
- **The page works in a sandbox.** Copy `templates/frame.html` next to `index.html`, run
  `python3 -m http.server` in that folder, and open `frame.html`. Check that the page
  renders. It should request only itself and the external HTTPS files you chose to keep.

The local sandbox is only similar to Google's, so check the real deployment too. Also run
the normal `vite build` to confirm that it still works.

### 4. Choose who can open the app

Use the access setting the user chose. If they did not choose one, use `DOMAIN` without
asking. Set `webapp.access` in `gas/appsscript.json`:

| Value | Who can open the app |
| --- | --- |
| `DOMAIN` | People in the user's Google Workspace domain (default) |
| `MYSELF` | Only the user who deploys it |
| `ANYONE` | Anyone with a Google account |
| `ANYONE_ANONYMOUS` | Anyone with the link |

Keep `"executeAs": "USER_DEPLOYING"`. Existing deployments keep their old settings until
you deploy them again, so check the access of each deployment you update.

With `DOMAIN` access, share the URL that includes the domain, which the scripts print by
default:

```text
https://script.google.com/a/<domain>/macros/s/<id>/exec
```

The shorter `/macros/s/<id>/exec` URL opens with the browser's default Google account. If
that account belongs to another domain, Google shows "Sorry, unable to open the file at
present" instead of offering the right account.

The scripts take the domain from `GAS_DOMAIN`, or from the email address of the deploying
user. Set `GAS_DOMAIN` when the deploying account belongs to a different domain than the
audience. For CI, set it as a GitHub Actions repository variable.

### 5. Ask the user to connect their account

Reuse an existing login if `npx clasp show-authorized-user` shows one. The user must
complete these steps themselves:

1. Turn on the Apps Script API at https://script.google.com/home/usersettings. Without it,
   every clasp API call fails.
2. Run `npx clasp login` in their terminal.

Run `npx clasp show-authorized-user` again to confirm the login.

### 6. Create the project and deploy production

1. Run `npm run setup:gas -- "Project title"`. Without a title, the script uses the name
   from `package.json`. It creates the project and saves its script ID in `.clasp.json`.
2. Commit `.clasp.json` and all other setup files. The script ID is not a secret. The script will not deploy `main`
   with uncommitted or untracked files unless you pass `--allow-dirty`.
3. Run `npm run deploy:gas` on `main`. The script builds and uploads the app, saves a new
   version, creates or updates the branch's deployment, and prints its URL.
4. Commit `deployments.json`. The first deployment of `main` creates this file to record
   the production deployment ID.
5. Deploy `main` again. Confirm that the version increased and the URL stayed the same.

With `MYSELF` or `DOMAIN` access, an automated browser that is not signed in will see
Google's sign-in page. This is expected. Do not enter credentials. Ask the user to open
the URL in their own browser, and run `npm run deployments:gas` to check the deployment
yourself.

### 7. Set up GitHub Actions

In `deploy-gas.yml`, adapt the Node version, package manager, type check,
and test commands to the project. The workflow:

- deploys after every push, once the type check and tests pass
- archives a branch's deployment when the branch is deleted
- runs one job at a time and never cancels a running job

In the cleanup job, keep using `github.event.ref` for the branch name. For delete events,
`GITHUB_REF_NAME` contains the default branch instead.

GitHub keeps one running and one waiting job by default. A newer job can replace the
waiting one, so some commits may not be deployed and some deleted branches may not be
cleaned up. Clean up missed branches by hand, starting with a preview:

```bash
npm run cleanup:gas -- --prune --dry-run
npm run cleanup:gas -- --prune
```

The workflow needs a repository secret named `CLASPRC_JSON` that contains the contents of
`~/.clasprc.json`. Tell the user that these are personal credentials and that CI will act
as that account. Suggest a dedicated Google account. If the repository has no remote,
explain that CI cannot run until it has one.

### 8. Document the setup

Write a short `DEPLOY.md` with the setup steps, the commands, and the limitations listed
below.

## Why the scripts work this way

Keep these decisions when you adapt the scripts:

- **Apps Script stores the branch mapping.** Each deployment has the description
  `branch:<name>`, so every computer and CI job sees the same mapping. A committed file
  for all branches would cause merge conflicts. `deployments.json` records only the
  production ID. If that deployment is missing, the script stops instead of creating a new
  production URL.
- **Two deployments with the same branch description cause an error.** The script does not
  guess which one is right.
- **The scripts read clasp's JSON output.** The text output changes between versions.
  `--json` is a global flag, so it goes before the command. Parsing starts at the first
  line that begins with `{` or `[`.
- **The scripts skip the `@HEAD` deployment.** `list-deployments` returns it, but it has no
  version number.
- **Uploads use `clasp push --force`.** Without it, clasp may skip the upload when the
  manifest changed.
- **A lock covers the upload, version, and deployment steps.** Uploading replaces the source
  code shared by all branches, so two deployments at once could save the wrong code. The
  lock works on one computer. It is replaced if its process has ended or it is more than 20
  minutes old. CI uses its own concurrency group, so nothing prevents a local deployment and
  a CI deployment from overlapping. Once CI works, recommend deploying only from CI.
- **Cleanup never archives production.** It skips the production branch and every ID in
  `deployments.json`. The `--prune` option archives deployments whose branch no longer
  exists on `origin`.

## Limitations to tell the user about

- **Versions:** Apps Script keeps up to 200 versions per project, and every deployment adds
  one. The deploy script warns once the version number reaches 180. Old versions can only be deleted by hand,
  under Project history in the Apps Script editor.
- **Shared project:** All branches share OAuth scopes, quotas, and the account that owns the
  project. Use separate projects for branches that need different settings.
- **Browser storage:** `localStorage` works, but Google chooses the origin it belongs to. Do
  not promise that previews and production store data separately. In browsers that block
  third-party storage, the app starts empty on every visit.
- **Page size:** Bundled data makes the page larger. A few megabytes is fine, and the build
  warns above 8 MB.

## If a deployment fails

Run `npm run deployments:gas` to check the branch's deployment before you try again.
Repeated attempts can use up versions or create an unwanted production URL.

Check the official documentation when Google, clasp, or GitHub behaves differently than
described here:

- [Apps Script deployments](https://developers.google.com/apps-script/concepts/deployments)
- [Web app access](https://developers.google.com/apps-script/manifest/web-app-api-executable)
- [Version limits](https://developers.google.com/apps-script/guides/versions)
- [GitHub concurrency](https://docs.github.com/en/actions/how-tos/write-workflows/choose-when-workflows-run/control-workflow-concurrency)

## Report the result

Tell the user:

- the production URL
- the access setting in effect
- what you tested, such as creating a deployment and updating it at the same URL
- what you did not test, such as a feature branch or CI
- what they still need to do, such as adding the CI secret or a Git remote
