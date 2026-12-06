// Opens a lab's web app in its own tab. The tab opens inside the click (so a popup blocker allows it) and goes to the
// address once the server has made it; on a failure the tab closes again and the reason is shown.
type Deps = {
  post: (path: string) => Promise<{ url: string }>
  open: () => { opener: unknown; location: { href: string }; close: () => void } | null
  fail: (message: string) => void
}

export async function openLabWeb(labId: string, name: string, d: Deps): Promise<void> {
  const tab = d.open()
  try {
    const v = await d.post(`/api/labs/${labId}/web/${encodeURIComponent(name)}`)
    if (tab) { tab.opener = null; tab.location.href = v.url } // the page is cross-origin now, so it can drop its opener
    else window.location.assign(v.url)
  } catch (e) {
    tab?.close()
    d.fail(e instanceof Error ? e.message : `${name} could not be opened`)
  }
}
