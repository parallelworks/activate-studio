/** The header the Studio's page sends with its requests: a page of another
 *  site cannot send one without a CORS preflight, which the Studio never
 *  grants, so the server knows its own page by it where the browser does not
 *  say (plain http on a host name) and a proxy rewrites Host
 *  (server-go/internal/sessions/othersite.go, OtherSite). */
export const OWN_REQUEST = { 'X-Studio-Request': '1' }
/** Sent besides it with a request the page makes by itself (a page read
 *  again as the window comes back, the counts, a warm-up): the server then
 *  tries no remote computer that refused the sign-in or did not answer,
 *  which only something the person does may try again
 *  (server-go/internal/remote/unreached.go). */
export const AUTO_REQUEST = { ...OWN_REQUEST, 'X-Studio-Auto': '1' }
