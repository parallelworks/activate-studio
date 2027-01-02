import type { LibrariesKnown } from './libraryState'
import { AUTO_REQUEST, OWN_REQUEST } from './ownRequest'
import { readAnswer, sharesReads } from './sharedRead'
import { TextConflict } from './textFiles'
import type { GufiCommand } from './components/GufiCommands'
import type { Omission } from './components/OmittedLine'
import { tellAnswered, tellLastSearch, type LastSearch, type LastSearches } from './lastSearch'
import type { GridSheetData } from './components/SheetGrid'
import type { MachineRef } from './machines'

/** An answer's JSON when it is OK; otherwise an Error carrying the server's
 * own message, so a page shows the failure in place of reading fields that
 * are not there. */
export async function okJSON<T = unknown>(r: Response): Promise<T> {
  const body = await r.json().catch(() => null)
  if (!r.ok) {
    const said = body && typeof body === 'object' && typeof (body as { error?: unknown }).error === 'string' ? (body as { error: string }).error : ''
    throw new Error(said || `The server answered ${r.status}.`)
  }
  return body as T
}

/** How the server begins a write a bucket refused (internal/libapi). */
export const BUCKET_REFUSED = 'The bucket refused this change'

/** How the server begins its refusal of a change to a library of a folder
 *  on this computer whose folder is not there (internal/libraries
 *  FolderGone). */
export const FOLDER_GONE = 'Its folder is not there now'

/** A bucket that refused a write leaves its library read only: the
 *  libraries are read again, so its controls grey out at once. So does a
 *  library whose folder went away since the page read them (a 409 on
 *  Rebuild or Access): every list of them, its card's included, reads its
 *  own again (libraryWatch.ts LIBRARIES_CHANGED_EVENT). */
export function noticeRefusal(status: number, message: string | undefined): void {
  if (typeof window === 'undefined') return
  if (status === 403 && message?.startsWith(BUCKET_REFUSED)) window.dispatchEvent(new Event('ade:config-changed'))
  if (status === 409 && message?.startsWith(FOLDER_GONE)) {
    window.dispatchEvent(new Event('ade:config-changed'))
    window.dispatchEvent(new Event('studio:libraries-changed'))
  }
}

/** A mounted library, as the server describes it. Paths stay on the server. */
export interface PublicLibrary {
  id: string
  label: string
  primary: boolean
  writable: boolean
  /** Why this viewer may not change a library others may: the main library
   *  for a signed-in person on a shared Studio, where only its
   *  administrators change it (labels included). */
  readOnlyWhy?: string
  /** The viewer may add new files and folders, though the library is
   *  otherwise read only for them (readOnlyWhy says why): the main library
   *  on a shared Studio, where Settings lets everyone who signs in add to
   *  it. Nothing there is replaced. */
  addOnly?: boolean
  pinned: boolean
  source: boolean
  /** vectors is the Studio's own (gvec); extVectors, vectors in GUFI's
   *  external databases (ext_vectors), which search by meaning reads too. */
  caps: { index: boolean; fullText: boolean; vectors: boolean; extVectors?: boolean }
  /** The cluster a user's own library lives on. */
  site?: string | null
  /** The cluster a library in a folder on the Studio's own server is on,
   *  where the Studio knows the cluster it runs beside. */
  host?: string | null
  /** Its level of search by meaning, for a library the Studio builds; null
   *  for an index it only reads, which uses the vectors it has (caps.vectors). */
  meaning?: MeaningLevel | null
  /** How deep it is indexed, for a library the Studio builds; null for an
   *  index it only reads, which stays as it was built. */
  depth?: IndexDepth | null
  /** Said of an index written by a GUFI before 0.8.0 that reads wrongly (it
   *  was rolled up); null for any other, which reads as it always did. */
  formatNote?: string | null
  /** The viewer's own space on the Studio's cluster, written as them. */
  space?: boolean
  /** A library the viewer built on one of their systems, written as them. */
  mine?: boolean
  /** One whose folder the viewer owns, so they can share it. */
  own?: boolean
  /** The viewer may run a full query export of it (every matching row, kept
   *  where the query runs or downloaded): a Studio's administrators, the
   *  library's owner, or everyone where the Studio's setting says so. */
  fullExport?: boolean
  /** A full export may also be downloaded: only on a Studio nobody signs in to. */
  fullDownload?: boolean
  /** The folder its files are in, where another library listed has its name
   *  and the viewer may know the folder. */
  folder?: string
  /** Where it is, whose account reads it, whether the viewer may write in
   *  it, and whether its index was built or connected. */
  access?: LibraryAccess
  /** A folder another account shared with the viewer: that account. */
  sharedFrom?: string
  /** A bucket library: its files are objects read one at a time. */
  fromBucket?: boolean
  /** Its name when nobody has named it, which clearing a name brings back. */
  defaultLabel?: string
  /** The name everyone else sees it by, where the viewer's own name hides it. */
  ownerLabel?: string
  /** Who sees a name the viewer gives it: everyone who sees the library, the
   *  people it is shared with as well, or the viewer alone. */
  nameSeenBy?: 'everyone' | 'shared' | 'you'
  /** The name it is shown by once the viewer's name for it is cleared. */
  nameBase?: string
  /** On the shared library while the assistant does not read it for the
   *  viewer (it follows its folders' permissions): the line the empty chat
   *  shows where a message would read it, since one would be refused. */
  assistantWhy?: string
  /** On the shared library while it follows its folders' permissions: what
   *  each part of a page closed to the viewer says before anything is
   *  tried (Query, the meaning map, the Stats page, which shows both, and
   *  attachments where the viewer's would go into it). */
  closedWhy?: ClosedWhy
  /** A library built here of a folder on this computer, on a Studio nobody
   *  signs in to: whether the person chose Read and write (on), and why the
   *  folder cannot be written now (then writable is false, whatever on
   *  says). Absent for every other library. */
  writeChoice?: WriteChoice
  /** A library built here of a folder on this computer whose folder is not
   *  there now (moved, renamed or deleted, or its drive not connected): the
   *  folder. Its sync waits and nothing is written in it until it is put
   *  back or the library is removed. */
  missing?: string
  /** The main library, where its folder is not there and was never
   *  indexed: the folder. It stays writable, and its first write makes it. */
  notMade?: string
  /** A library built here, or the main library, whose folder the last sync
   *  found with nothing at all in it, most likely a drive not connected:
   *  the folder. The index is kept as it was until the folder has files
   *  again, or Rebuild empties it. */
  empty?: string
  /** That folder is another than the one indexed, so its drive is most
   *  likely not connected: nothing is written in it until it is back, or
   *  Rebuild uses it as it is. */
  emptyOther?: boolean
  /** Folders in it the last sync kept as the last pass indexed them, by
   *  their full paths: empty now where the index holds files, most likely
   *  drives not connected. */
  heldFolders?: string[]
  /** Why nothing is written in its folder now, where a sync holds it (found
   *  empty and another than the one indexed, or the main folder not there):
   *  what the pages say where they would otherwise call it read only. */
  heldWhy?: string
}
/** PublicLibrary.writeChoice. */
export interface WriteChoice { on: boolean; why?: string }
/** A library here that a folder being added is in (in) or holds: its id
 *  ('kb' for the main one), its name, the folder in it ('' for its top), and
 *  the line Add shows (POST /api/libraries/build/check). */
export interface LibraryOverlap { library: string; label: string; path: string; in: boolean; text: string }
/** Whether Read and write may be chosen for a folder on this computer being
 *  added, and why not where it may not. Absent where the choice does not
 *  apply (sign-in on). */
export interface WriteOffer { offered: boolean; why?: string }
/** The parts of pages PublicLibrary.closedWhy speaks for. */
export interface ClosedWhy { query?: string; map?: string; stats?: string; attachments?: string }
/** How much of a library search by meaning covers; follows the depth. */
export type MeaningLevel = 'off' | 'documents' | 'full' | 'whole'
/** How deep a library is indexed, each stop adding to the one before:
 *  names; the words inside files; text in images and scans (OCR); search by
 *  meaning over documents; over every file with text; and over every
 *  passage of every file with text. */
export type IndexDepth = 'names' | 'text' | 'ocr' | 'meaning-documents' | 'meaning-full' | 'meaning-whole'
/** Settings' listing adds where each library points. */
export interface SettingsLibrary extends PublicLibrary {
  indexRoot: string
  sourceRoot: string | null
  /** Another host that has the library's files, where originals are also read. */
  readThrough?: ReadThrough | null
  /** A library the Studio builds of a folder on this computer. */
  build?: {
    indexDir: string; managed: boolean; state: 'building' | 'ready' | 'updating' | 'failed'
    error: string | null; builtAt: string | null; files: number | null; dirs: number | null; progress: BuildProgress | null
  } & BuildNotes
  /** A copy library: a folder in a Transfers location that Studio copies here and keeps in step. */
  copyOf?: LibraryCopyOf | null
  /** A bucket library: an ACTIVATE bucket, or an rclone remote's folder, indexed from its listing. */
  bucket?: LibraryBucket | null
  /** Why the viewer may not remove it: one of the deployment's libraries on a
   *  Studio with sign-in, for someone who does not administer it. */
  removeWhy?: string
  /** What search says of the folders its last pass could not read, as
   *  "a folder could not be read (…)". */
  unreadable?: string
  /** A library of a folder on this computer: the other libraries here its
   *  folder is in or holds, as Add a library said them. */
  overlap?: LibraryOverlap[]
}
/** Where a bucket library's listing comes from, how often Studio lists it,
 *  and what the last listing found (POST /api/libraries/bucket). */
export interface LibraryBucket {
  /** The ACTIVATE bucket's URI (pw://<namespace>/<bucket>) and the folder in
   *  it, or the Transfers location id (rclone:<remote>) and the bucket and
   *  prefix in it. */
  location: string; path: string
  label?: string
  /** An ACTIVATE bucket's cloud and region, and another address its store is
   *  asked at. */
  csp?: string; region?: string; endpoint?: string
  /** How an ACTIVATE bucket was last read: the store itself ('direct') or
   *  through the pw CLI ('pw'), and why not the store. */
  route?: string; routeWhy?: string
  /** A listing waits for its owner, whose sign-in the Studio does not keep. */
  waits?: boolean
  /** Minutes between listings; 0 only when asked. */
  every: number
  listedAt: string | null
  objects: number; bytes: number; folders: number; skipped: number
  /** List requests the last listing took, about one per 1,000 objects. */
  requests: number
  /** The s3 provider rclone's configuration names, '' when none. */
  provider: string
  seconds: number
  error: string | null
  /** A listing is running now. */
  listing: boolean
  /** The objects' text is read after each listing (off until asked), and
   *  is being read now. */
  text: boolean; reading: boolean
  /** The bucket's name in a spread tree, set at the first text pass. */
  fsid?: string
  /** What the last text pass did; absent before the first. */
  textPass?: BucketTextPass | null
}
/** What a bucket library's last text pass did. */
export interface BucketTextPass {
  at: string
  /** Objects read, by outcome: text, empty, skipped, changed, missing, failed. */
  read: Record<string, number>
  bytes: number; requests: number; seconds: number
  /** Objects of the library with text now. */
  files: number
  /** Bytes a second of the last pass that read a megabyte or more; 0 before one. */
  rate: number
  missing: string[]
  stopped?: boolean
  error: string | null
}
/** What a text pass of a bucket library would read now
 *  (GET /api/libraries/<id>/bucket/text). */
export interface BucketTextEstimate {
  objects: number; bytes: number
  done: number; doneBytes: number
  over: number; overBytes: number
  other: number; maxBytes: number
  provider: string
  rate: number
}
/** How often a bucket library is listed again, as offered. */
export const BUCKET_EVERY: { value: number; label: string }[] = [
  { value: 60, label: 'Every hour' }, { value: 360, label: 'Every 6 hours' }, { value: 1440, label: 'Once a day' }, { value: 0, label: 'Only when I ask' },
]
/** AWS S3 Standard prices the estimates use, in US dollars: LIST requests
 *  per 1,000, and data out to the internet per GB (the first 10 TB a
 *  month). Other providers set their own. */
export const S3_LIST_PER_1000 = 0.005
export const S3_EGRESS_PER_GB = 0.09
/** AWS S3 Standard GET requests per 1,000, in US dollars. */
export const S3_GET_PER_1000 = 0.0004
/** The rate a text pass is assumed to read at before one has measured it,
 *  in bytes a second. */
export const ASSUMED_TEXT_RATE = 25e6
/** What a bucket library's text pass costs, in sentences: the money where
 *  the provider is AWS, and the time at the measured or assumed rate. */
export function textCost(e: BucketTextEstimate): { money: string; time: string } {
  const gb = e.bytes / 1e9
  const dollars = (n: number) => (n < 0.01 ? 'under $0.01' : `about $${n.toFixed(2)}`)
  const money = e.objects === 0 ? 'Nothing is read, so nothing is charged.'
    : e.provider === 'AWS'
      ? `Each object is one GET request, and its bytes leave the store: ${dollars(gb * S3_EGRESS_PER_GB)} in data out to the internet and ${dollars(e.objects / 1000 * S3_GET_PER_1000)} in requests, at S3 Standard prices. Data out to a machine in the same AWS region is free.`
      : 'Each object is one request, and its bytes leave the store. A store on premises charges nothing for that; a cloud provider\'s own prices for requests and data out apply.'
  const rate = e.rate > 0 ? e.rate : ASSUMED_TEXT_RATE
  const secs = e.bytes / rate + e.objects * 0.05
  const span = secs < 90 ? `${Math.max(1, Math.round(secs))} seconds` : secs < 5400 ? `${Math.round(secs / 60)} minutes` : `${(secs / 3600).toFixed(1)} hours`
  const time = e.objects === 0 ? '' : e.rate > 0
    ? `At the ${(e.rate / 1e6).toFixed(1)} MB a second the last pass read, it takes about ${span}.`
    : `At ${ASSUMED_TEXT_RATE / 1e6} MB a second it takes about ${span}; the first pass measures the real rate, which depends on the link to the store.`
  return { money, time }
}
/** One of the viewer's ACTIVATE buckets (GET /api/libraries/buckets). */
export interface PwBucket {
  uri: string; name: string; namespace: string; label: string
  /** aws, google, azure or oracle. */
  csp: string
  region: string
  ready: boolean
  /** Why it cannot be read here; absent when it can be tried. */
  why?: string
}
const CLOUD: Record<string, string> = { aws: 'AWS', google: 'Google Cloud', azure: 'Azure', oracle: 'Oracle Cloud' }
/** A bucket's endpoint as a choice: the store's own, those the administrator
 *  lists, and the one it has when that is listed no more. */
export const endpointItems = (listed: string[], now: string) =>
  [{ value: '', label: 'The store\'s own' }, ...[...new Set([...listed, ...(now ? [now] : [])])].map(e => ({ value: e, label: e.replace(/^https:\/\//, '') }))]

/** Where an ACTIVATE bucket is kept, in words. */
export const pwBucketPlace = (b: Pick<PwBucket, 'csp' | 'region'>): string => [CLOUD[b.csp] ?? b.csp, b.region].filter(Boolean).join(' ')
/** What is in a folder of one of them. */
export interface PwBucketFolder { path: string; parent: string | null; dirs: string[]; objects: number; more: boolean }
/** What one listing of a bucket library costs, in words: the requests it
 *  takes, priced at AWS's rate where AWS is the provider. */
export function listingCost(b: Pick<LibraryBucket, 'requests' | 'provider' | 'every' | 'route'>): string {
  if (b.route === 'pw') return `${b.requests.toLocaleString()} ${b.requests === 1 ? 'run' : 'runs'} of pw buckets a listing, each at least one list request`
  const reqs = `${b.requests.toLocaleString()} list ${b.requests === 1 ? 'request' : 'requests'}`
  if (b.provider === 'AWS') {
    const each = b.requests / 1000 * S3_LIST_PER_1000
    const month = b.every > 0 ? each * (30 * 24 * 60 / b.every) : 0
    const money = (n: number) => (n < 0.01 ? 'under $0.01' : `about $${n.toFixed(2)}`)
    return `${reqs} a listing, ${money(each)} at S3 Standard prices${b.every > 0 ? `, ${money(month)} a month at this interval` : ''}`
  }
  // rclone names a store it has no profile for "Other".
  const whose = b.provider && b.provider !== 'Other' ? `${b.provider}'s` : "the store's"
  return `${reqs} a listing; ${whose} own request prices apply, and a store on premises has none`
}
/** Where a bucket library's listing comes from, in words. */
export function bucketWhere(b: Pick<LibraryBucket, 'location' | 'path' | 'label'>): string {
  return `${b.label || b.location.replace(/^rclone:|^pw:\/\//, '')}${b.path ? `, ${b.path}` : ''}`
}
/** Where a copy library's files come from, how often Studio looks, and
 *  what the last look found (POST /api/libraries/copy). */
export interface LibraryCopyOf {
  /** The Transfers location id, and the folder in it ('' for its top). */
  location: string; path: string
  /** The location's label when the library was added. */
  label?: string
  /** What the location is and its computer, where another place has its name too. */
  which?: string
  /** Minutes between looks for changes; 0 only when asked. */
  every: number
  checkedAt: string | null; changedAt: string | null; transfer: string | null
  files: number; deleted: number; error: string | null
  /** The last look found the location's folder with no files, and kept the copy's `kept` files. */
  sourceEmpty?: boolean; kept?: number
  /** The Update now look the last look was, as its answer named it; none for a timed look. */
  look?: string
  /** The transfer of a look running now. */
  /** A look for changes is asked for or running. */
  looking: boolean
  running: string | null
}
/** How often a copy library looks for changes, as offered. */
export const COPY_EVERY: { value: number; label: string }[] = [
  { value: 5, label: 'Every 5 minutes' }, { value: 15, label: 'Every 15 minutes' }, { value: 60, label: 'Every hour' },
  { value: 360, label: 'Every 6 hours' }, { value: 1440, label: 'Once a day' }, { value: 0, label: 'Only when I ask' },
]
/** Where a copy library comes from, in words: the location and the folder. */
export function copyWhere(c: Pick<LibraryCopyOf, 'location' | 'path' | 'label' | 'which'>): string {
  return `${copyFrom(c)}${c.path ? `, ${c.path}` : ''}`
}
/** Its location alone, told from another place of the same name. */
export const copyFrom = (c: Pick<LibraryCopyOf, 'location' | 'label' | 'which'>): string =>
  c.label ? `${c.label}${c.which ? ` (${c.which})` : ''}` : c.location
/** The host a library's originals are also read through, as Settings shows it. */
export interface ReadThrough { destination: string; port: number | null; sshOptions: string | null; root: string | null }
/** The fields of that host as typed. */
export interface ReadThroughInput { destination: string; sshOptions?: string; root?: string }
/** How far a build has got: a phase, and folders indexed so far. */
export interface BuildProgress { phase: string; done: number; total: number; current: string | null }
/** What the last pass over a folder here left unread, and how it reads
 *  (libraries.BuildNotes): documents no reader could read, files a cloud
 *  storage provider keeps online only, whether those are downloaded and
 *  read too, and the type of the network share the folder is on. */
export interface BuildNotes {
  unread?: number
  /** The first 50 files of `unread`, by path below the library's folder, with why. */
  unreadFiles?: UnreadFile[]
  /** Documents that were read but whose text is not in the index; the index log names them. */
  notIndexed?: number
  onlineOnly?: number
  download?: boolean
  share?: string
  /** The folder is in a cloud storage provider's folder, whose files can be online only. */
  cloud?: boolean
  /** Scanned documents read in part, from the library's extraction cache. */
  pagesNotRead?: PagesNotRead
}
/** A file a pass could not read, and why in a few plain words. */
export interface UnreadFile { path: string; reason: string }
/** The scanned documents a library read in part: how many, the pages
 *  they left unread in all, and the first 50 with what was not read. */
export interface PagesNotRead { documents: number; pages: number; files?: { path: string; said: string }[] }
/** A user's own library on one of their clusters, or on another machine over ssh. */
/** A system on the platform, as pw ssh names it. */
export interface PwSystem {
  name: string; label: string; status: string; running: boolean; type: string | null
  /** Whose it is, where the platform says. */
  owner?: string
  /** What picks its icon (code/machineIcon.ts), where the platform says. */
  imageUrl?: string; csp?: string; schedulerType?: string; os?: string
}
export interface PwSystems { usable: boolean; why: string | null; systems: PwSystem[]; error: string | null }

/** The threads a library's computer runs queries and builds with, and
 *  where the count comes from: set here for the computer, set for all by
 *  STUDIO_REMOTE_THREADS, its processors (up to `own`), "unsaid" for the 4
 *  where it does not say, or "notRead" before it is first asked. */
export interface ComputerThreads {
  threads: number
  from: 'computer' | 'variable' | 'processors' | 'unsaid' | 'notRead'
  /** The processors the computer said it has, where it did. */
  processors?: number
  most: number
  own: number
  mayChange: boolean
  why?: string
}

export interface UserLibrary {
  id: string; label: string; site: string; sourceDir: string; sourceRoot: string | null; indexRoot: string | null
  transport?: 'pw' | 'ssh'
  /** An index that was there already, connected rather than built. */
  existing?: boolean
  /** The folder of the index the Studio built there, which Remove can delete. */
  indexFolder?: string
  /** It is being moved to other storage, and, when done, the folder its
   *  files were copied from, which still holds them. */
  moving?: boolean
  /** While it is moved, the folder its files go in, where they move too. */
  movingTo?: string
  oldFolder?: string
  destination?: string | null
  /** Over ssh: user@host as ssh reaches it (options and ~/.ssh/config applied), once known. */
  reached?: string | null
  /** The machine it is on as the Studio names it everywhere: over ssh the
   *  user@host ssh reaches, so a host, user@host or an ssh config alias for
   *  one account on one host are one machine; else its site. Matches the
   *  library list's site for the same library. */
  machine?: string
  /** Over ssh: its host as it was added, with its port (Library.SSHSite's
   *  form), what it is shown by; the address ssh reaches goes in a title. */
  shown?: string | null
  port?: number | null
  /** Over ssh: the options its ssh runs with, as typed, and the jump host they name. */
  sshOptions?: string | null
  jump?: string | null
  /** Another host that has the library's files, where originals are also read. */
  readThrough?: ReadThrough | null
  state: 'building' | 'ready' | 'updating' | 'failed'
  run: { slug: string; mode: 'build' | 'update'; startedAt: string } | null
  error: string | null; builtAt: string | null; directories: number | null; files: number | null
  scheduler: { partition?: string; account?: string } | null
  /** Whether the index carries the Studio's text and vector tables. */
  fullText?: boolean
  vectors?: boolean
  /** An index connected as it is whose connection test ran past its minute:
   *  its whole index is still being counted, and until then it is searched
   *  both ways and never taken to have no text. */
  counting?: boolean
  /** Why its last search was refused, or what it left out; absent once one, or a Check, goes through. */
  lastSearch?: LastSearch | null
  /** Its level of search by meaning, for one the Studio builds; null otherwise. */
  meaning?: MeaningLevel | null
  /** How deep it is indexed, for one the Studio builds; null otherwise. */
  depth?: IndexDepth | null
  /** As PublicLibrary.formatNote, for the index on the cluster. */
  formatNote?: string | null
  /** Built by the Studio on the remote system over the session; where the
   *  index is written, and how far a build has got. */
  built?: boolean
  indexDir?: string | null
  progress?: BuildProgress | null
  /** The depth its index was last built at, once a build has recorded one,
   *  and the depth of the build running now. */
  builtDepth?: IndexDepth | null
  buildingDepth?: IndexDepth | null
  /** What its last finished build could not read or embed, in words. */
  gaps?: string[]
  /** The viewer's own space: the cluster account, and whether its file
   *  system takes POSIX ACLs. */
  space?: { account: string; acl: boolean; fs: string } | null
  /** Built by the Studio on one of the viewer's systems, so read and
   *  written as them in the Library. */
  mine?: boolean
  /** One whose folder the viewer owns, so they can share it. */
  own?: { account: string; acl: boolean; fs: string } | null
  /** Why the Library does not write in its folder: another account could
   *  change where a write goes, and the Studio's write helper, which nobody
   *  can send elsewhere, cannot run there. */
  readOnlyWhy?: string | null
  /** Who else can change what is in a folder the Library writes in. */
  othersWrite?: string | null
  /** Added with a share that could not be set: why. */
  shareError?: string
  access?: LibraryAccess
  /** A folder another account shared with the viewer. */
  shared?: { from: string; access: 'read' | 'write'; share: string } | null
}

/** A library in the terms Add a library asks them in (server
 *  libraries.Access). */
export interface LibraryAccess {
  where: 'here' | 'system' | 'bucket'
  system?: string
  via?: 'pw' | 'ssh' | 'workflow'
  readAs: 'you' | 'studio'
  write: boolean
  sharedFrom?: string
  index: 'built' | 'connected'
  /** Who can open the library here and who changes its files, in a line the
   *  server writes from what it enforces; absent where nobody signs in. */
  who?: string
}

/** What GET /api/user-libraries/space says: whether a space can be made,
 *  or why not, on which cluster, and the viewer's spaces. */
/** A cluster as the note on folders under home reads it: a cloud cluster's
 *  home can be lost when its nodes are replaced or it is destroyed. */
export interface CloudHome {
  cluster: string
  cloud: boolean
  type?: string | null
  /** Home there, and whether it is itself on shared storage (so kept). */
  home?: string | null
  homeShared?: boolean
  /** Shared storage mounted there (NFS, Lustre, a bucket), with a folder of
   *  the viewer's own on each where they can write. */
  storage?: { path: string; fs: string; kind: string; folder: string | null }[]
  /** A folder for My library on that storage. */
  suggested?: string | null
  /** Where pw code works for the viewer there by default, on that
   *  storage: chats (with no My library there) and agents. */
  pwcode?: { chat: string; agents: string } | null
  error?: string
}

/** Where a library would move to: its index, and its folder where that moves
 *  too; or why it cannot now. */
export interface MovePlan { index: string | null; folder: string | null; why: string | null }
/** A library of the viewer's whose folder or index is gone from its system, or is there and
 *  cannot be read now (Unread: its permissions, or a mount that does not
 *  open), with its card's line (GET /api/user-libraries/there). */
export interface LibraryGone {
  id: string; folderGone: boolean; indexGone: boolean; folderUnread?: boolean; indexUnread?: boolean
  /** Its computer could not be asked: it refused the sign-in, or did not
   *  answer. The cards do not ask it again by themselves; Check does. */
  unreached?: 'sign-in' | 'answer'
  line: string
}
export interface SpaceStatus {
  available: boolean; why: string; cluster: string; suggested: string; spaces: string[]
  /** What reaches the cluster as the person: their ACTIVATE sign-in, a key they pasted, or nothing yet. */
  credential?: 'sign-in' | 'key' | ''
  /** Each person can sign in with ACTIVATE on this Studio. */
  signInOffered?: boolean
  /** The viewer reaches their clusters over pw ssh with a credential of their own. */
  pw?: boolean
  /** A host over plain ssh can hold it: a Studio one person uses, sign-in off. */
  ssh?: boolean
}
/** The space check: its steps, the folder, and what it would create. */
export interface SpaceCheck {
  ok: boolean; steps: { name: string; ok: boolean; detail: string; warn?: boolean; short?: string }[]
  sourceRoot: string; create: string[]; account: string; acl: boolean; fs: string
  /** The folder the index goes in. */
  indexDir?: string
  /** The viewer owns the folder, or will once it is made. */
  owned?: boolean
  /** Who else can change what is in it; null where nobody can. */
  othersWrite?: string | null
  /** Why the Library would not write in it; null where it would. */
  readOnly?: string | null
  /** Whether the viewer can share it, and why not. */
  canShare?: boolean; shareWhy?: string | null
  /** Why it cannot be My library; null where it can. */
  myLibraryWhy?: string | null
  /** The viewer's account can write in the folder itself. */
  writable?: boolean
  /** What search by meaning needs there: about how many megabytes the first
   *  build sends, or why there is none; neither where it is there. */
  embedMB?: number; embedWhy?: string
  /** Of the folders in `create`, those made with sudo: the account cannot
   *  write where they go, and has sudo there without a password. */
  sudo?: string[]
  /** Folders offered in place of one typed: one or two letters off. */
  choices?: FolderChoice[]
}
/** A folder offered in place of the one typed, for the folder to index
 *  (source) or the index folder. */
export interface FolderChoice { field: 'source' | 'index'; path: string }
/** What a folder holds, as far as was looked (`partial`: at least this). */
export interface FolderCount { files: number; bytes: number; kinds: { name: string; files: number }[]; partial?: boolean }
/** A folder to index on one of the viewer's systems. */
export interface SpaceAsk { sourceRoot: string; cluster?: string; destination?: string; sshOptions?: string; indexRoot?: string; gufiBin?: string }
/** A folder of a space shared with an account, a group or every account. */
/** A cluster's people and groups to share with (GET
 *  /api/user-libraries/share-names). Partial is a list the cluster gave
 *  only part of, or none of, with why; a typed name still goes. */
export interface ShareNames {
  cluster: string
  users: { name: string; full?: string }[]
  groups: { name: string; mine?: boolean; activate?: { description?: string; members: number } }[]
  /** The viewer's ACTIVATE groups a share there cannot name, and why. */
  absent?: { name: string; description?: string; members: number; why: string }[]
  partial: boolean
  why?: string
}

export interface FolderShare {
  id: string; from: string; space: string; path: string; label: string; folder: string
  kind: 'user' | 'group' | 'everyone'; name: string; access: 'read' | 'write'; createdAt: string
  /** The system the folder is on, by name. */
  site?: string
  recipients: number
  /** Shared with the viewer: their library of it, once added. */
  library?: string
}
/** The viewer's pw CLI sign-in on a Studio several people use. */
export interface PlatformSignIn {
  /** expired: kept, but it stopped working (renewing it failed, or the
   *  platform refused its token); message says why, and the person signs in again. */
  state: 'none' | 'starting' | 'waiting' | 'signed-in' | 'expired' | 'failed'
  host?: string; url?: string; code?: string; account?: string; signedInAt?: string; message?: string; startedAt?: string
}

import { failure } from './requestErrors'
export { failure, NO_ANSWER, NoAnswer, statusOf } from './requestErrors'

/** The error a route answered, or what was asked for and its status. */
async function errorOf(res: Response, what: string): Promise<string> {
  const data = await res.json().catch(() => ({})) as { error?: string }
  return data.error ?? `Could not read ${what}: ${res.status}`
}

/** What is left out of every library the Studio builds that has no lists
 *  of its own, and of the main folder: folder names, and file types whose
 *  files keep their names but are not read. */
export interface AllSkipLists {
  dirs: string[]; types: string[]; default: string[]
  /** A list is there but cannot be read: the defaults show in its place,
   *  nothing is indexed, and a save does not write over it. */
  unread?: string
}

/** The main library's links that lead outside it (GET /api/index/links):
 *  whether they are held to folders, those folders, and the links not
 *  opened (at most the first 200 of count). */
export interface LibraryLinksState {
  held: boolean
  folders: string[]
  count: number
  refused: { path: string; target: string; own?: boolean }[]
}

/** What one library leaves out, and whether each list is its own or the
 *  list for all, which it follows. */
export interface SkipLists {
  dirs: string[]
  types: string[]
  /** One of its lists, or of the lists for all, cannot be read: which and why. */
  unread?: string
  ownDirs: boolean
  ownTypes: boolean
  all: { dirs: string[]; types: string[] }
}

/** `auto`: a read the page makes by itself (AUTO_REQUEST). */
async function sendJson<T>(method: string, url: string, body?: unknown, auto = false): Promise<T> {
  // A request with no body carries no JSON content type, which the server
  // refuses with an empty body.
  const own = auto ? AUTO_REQUEST : OWN_REQUEST
  const res = await fetch(url, body === undefined ? { method, headers: own } : { method, headers: { ...own, 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
  const data = await res.json().catch(() => ({}))
  noticeRefusal(res.status, (data as { error?: string }).error)
  if (!res.ok) throw failure(res.status, data, url)
  return data as T
}

/** A text file as a save left it. */
export interface TextSaved {
  path: string; version: string; size: number
  /** Its library updates its own index after the change. */
  reindexing?: boolean
}

let warmedAt = 0
/** Asks the server to open the sessions to the hosts of the viewer's
 *  libraries, at most every two minutes, without waiting; the Library, Search
 *  and Query call it as they open. Nothing is shown either way. */
export function warmRemoteHosts(now = Date.now()): void {
  if (now - warmedAt < 120_000) return
  warmedAt = now
  void api.warmUserLibraries().catch(() => {})
}

/** What the Library view's side panel shows for a folder or file, from its index. */
export interface EntryDetails {
  path: string
  name: string
  type: 'dir' | 'file'
  library: { id: string; label: string; kind: string; site: string | null; writable: boolean
    /** Its folder on this computer, where it is not there any more (PublicLibrary.missing). */
    missing?: string }
  index: string | null
  /** The library's own folder, for the main library or one built here of a
   *  folder on this computer, shown in place of its index. */
  folder?: string
  fullText: boolean
  size: number
  files: number
  dirs: number
  mtime: number
  types: { ext: string; count: number; bytes: number }[]
  labels: { own: string[]; inherited: string[]; within: { label: string; count: number }[] }
  /** False for a remote library's whole index before it is counted: files
   *  and dirs are from its connection test, size and types unknown. */
  counted?: boolean
  /** Not counted, and nothing says how many files and folders it holds:
   *  files and dirs are 0 then, not a count. */
  unknown?: boolean
  ms: number
}

// ---- which library requests address ----
// The primary is 'kb' and is what every request meant before libraries
// existed, so it is sent as nothing at all. Views read the current library
// through the helpers below and never build the query string themselves.
//
// The choice is kept per tab (session storage), so a reload keeps it and a
// new tab starts from the default: All libraries where there is more than
// one, else the primary. The library count is remembered from the last
// configuration so the first requests already use the right default.
const LIB_KEY = 'ade-library'
const COUNT_KEY = 'ade-library-count'
const PRIMARY = 'kb'
const ALL = 'all'
const stored = (): string | null => { try { return sessionStorage.getItem(LIB_KEY) } catch { return null } }
const defaultLibrary = (count: number): string => (count > 1 ? ALL : PRIMARY)
let current: string = stored() ?? (() => { try { return defaultLibrary(Number(localStorage.getItem(COUNT_KEY)) || 0) } catch { return PRIMARY } })()
const listeners = new Set<(id: string) => void>()
export function currentLibrary(): string { return current }
/** Whether what the page shows is, or takes in, the library id. */
export function showsLibrary(id: string): boolean { return current === ALL || current === id }
export function setLibrary(id: string): void {
  current = id || PRIMARY
  try { sessionStorage.setItem(LIB_KEY, current) } catch { /* storage unavailable */ }
  for (const fn of listeners) fn(current)
}
/** Called with the configured libraries: falls back to the default when
 *  the tab has no choice of its own or its choice no longer exists. */
let knownIds: string[] = []
export function settleLibraries(ids: string[]): void {
  knownIds = [...ids]
  try { localStorage.setItem(COUNT_KEY, String(ids.length)); localStorage.removeItem(LIB_KEY) } catch { /* storage unavailable */ }
  const mine = stored()
  const want = mine && (mine === ALL ? ids.length > 1 : ids.includes(mine)) ? mine : defaultLibrary(ids.length)
  if (want === current) return
  current = want
  for (const fn of listeners) fn(current)
}
/** A file link's path as the open library reads it. A link names its
 *  library with &lib=, or none for the main one; in All mode paths start
 *  with their library's id, so the link's path gets that prefix unless it
 *  already starts with a library's id (a link made while All was open). */
export function linkTarget(path: string, lib?: string): string {
  if (current !== ALL) return path
  const first = path.replace(/^\/+/, '').split('/')[0]
  if (!lib && knownIds.includes(first)) return path
  return `${lib ?? PRIMARY}/${path.replace(/^\/+/, '')}`
}
export function onLibraryChange(fn: (id: string) => void): () => void {
  listeners.add(fn)
  return () => { listeners.delete(fn) }
}

/** In All mode a path reads `<library id>/<path>`: its library and the path
 *  inside it. Null for the top level, which is no library's. */
export function splitLibraryPath(p: string): { id: string; rel: string } | null {
  const parts = String(p ?? '').replace(/^\/+/, '').split('/')
  return parts[0] && parts[0] !== ALL ? { id: parts[0], rel: parts.slice(1).join('/') } : null
}

/** The library a write on `path` goes to: in All mode the one its prefix
 *  names (All itself for the top level), else the library selected. */
export function libraryOf(p: string): string {
  return current === ALL ? splitLibraryPath(p)?.id ?? ALL : current
}
/** A path on screen as its library and the path there. */
export function itemOf(p: string): { library: string; path: string } {
  const clean = p.replace(/^\/+/, '')
  if (current !== ALL) return { library: current, path: clean }
  const t = splitLibraryPath(clean)
  return { library: t?.id ?? ALL, path: t?.rel ?? '' }
}
// Routes that take All mode's prefixed paths themselves, when read (GET).
// Every other request addresses one library, so in All mode a request on a
// path goes to that path's library, which is what keeps files viewable and
// the writable library writable while All is selected. Deleting a file is
// such a request, though its route reads the combined path for a GET.
const ALL_AWARE = new Set(['/api/kb/tree', '/api/kb/file', '/api/kb/download', '/api/search', '/api/kb/stats'])
// A path that names a library's top folder addresses nothing to change or
// read inside it; a directory may (an upload or a paste into the library).
const target = (key: string, p: string) => {
  const t = splitLibraryPath(p)
  return t && (t.rel || key === 'dir' || key === 'dest') ? t : null
}
/** The library a request on `path` goes to in All mode, to put back on the
 *  paths the request returns. */
function prefixFor(p: string): (x: string) => string {
  const t = current === ALL ? splitLibraryPath(p) : null
  return t ? (x: string) => (x ? `${t.id}/${x}` : t.id) : (x: string) => x
}

/** Append the current library to a URL that already has a query string, or
 *  none. `method` is the request's: only a GET takes All mode's paths as they are. */
export function withLibrary(url: string, method: string = 'GET'): string {
  // A request that names its own libraries (Search's and Query's scope) keeps them.
  if (/[?&]library=/.test(url)) return url
  if (current === PRIMARY) return url
  if (current === ALL) {
    const [route, query = ''] = url.split('?')
    if (!ALL_AWARE.has(route) || method !== 'GET') {
      const pairs = query.split('&').filter(Boolean).map(kv => { const i = kv.indexOf('='); return [kv.slice(0, i < 0 ? kv.length : i), i < 0 ? '' : kv.slice(i + 1)] })
      const at = pairs.findIndex(([k]) => k === 'path' || k === 'dir')
      const t = at >= 0 ? target(pairs[at][0], decodeURIComponent(pairs[at][1])) : null
      if (t) {
        pairs[at] = [pairs[at][0], encodeURIComponent(t.rel)]
        if (t.id !== PRIMARY) pairs.push(['library', encodeURIComponent(t.id)])
        return `${route}?${pairs.map(([k, v]) => `${k}=${v}`).join('&')}`
      }
    }
  }
  return url + (url.includes('?') ? '&' : '?') + 'library=' + encodeURIComponent(current)
}
function withLib<T extends object>(body: T): T & { library?: string } {
  if (current === PRIMARY) return body
  if (current === ALL) {
    const b = body as Record<string, unknown>
    const single = ['path', 'dir', 'dest'].filter(k => typeof b[k] === 'string')
    const many = Array.isArray(b.paths) ? (b.paths as unknown[]).map(String) : []
    // An action on no path (a sync, say) acts on the primary.
    if (!single.length && !many.length) return body
    const ts = [...single.map(k => target(k, String(b[k]))), ...many.map(p => target('path', p))]
    const id = ts[0]?.id
    if (id && ts.every(t => t && t.id === id)) {
      const out: Record<string, unknown> = { ...b }
      for (const k of single) out[k] = splitLibraryPath(String(b[k]))!.rel
      if (many.length) out.paths = many.map(p => splitLibraryPath(p)!.rel)
      return (id === PRIMARY ? out : { ...out, library: id }) as T & { library?: string }
    }
  }
  return { ...body, library: current }
}

export type OfficeBlock =
  | { t: 'h'; level: number; text: string }
  | { t: 'p'; text: string; level?: number; list?: boolean }
  | { t: 'table'; rows: string[][] }
  | { t: 'img'; media: string }
export type OfficeOutline =
  | { kind: 'slides'; slides: { n: number; title: string; blocks: OfficeBlock[] }[]; truncated: boolean }
  | { kind: 'document'; blocks: OfficeBlock[]; truncated: boolean }
  | { kind: 'sheets'; sheets: { name: string; rows: string[][]; truncated: boolean }[]; truncated: boolean }

export interface KbEntry {
  name: string
  path: string
  type: 'dir' | 'file'
  size: number
  mtime: number
  kind: 'text' | 'extracted' | 'image' | 'model' | 'binary' | 'dir'
  tags?: string[]
}

/** A file's size and time without its contents (GET /api/kb/stat); `ns`
 *  is the time to the nanosecond where the Studio knows it. */
export interface FileStat { type: 'file' | 'dir'; size: number; mtime: number; ns?: number }

/** How often the open file and its folder are looked at (live.ts), when no
 *  write the Studio made says to look at once: a change made on disk or by
 *  a sync shows within this. */
export const FOLLOW_MS = 10_000
/** What the viewer follows of the open file: its size and time. */
export const statPath = (path: string) => withLibrary(`/api/kb/stat?path=${encodeURIComponent(path)}`)
/** What the tree follows of a folder: its listing, as api.tree reads it. */
export const treePath = (path: string, hidden = false) => withLibrary(`/api/kb/tree?path=${encodeURIComponent(path)}${hidden ? '&hidden=1' : ''}`)

export interface FileContent {
  path: string
  kind: KbEntry['kind']
  size: number
  mtime: number
  truncated: boolean
  content: string | null
  source: 'raw' | 'extracted' | 'none'
  /** Where extracted text is from: the library's index ('index'), or the
   *  text read from the file for it, kept beside the index ('read'), which
   *  the index may not hold. */
  textFrom?: 'index' | 'read'
  format?: 'markdown' | 'text'
  /** The pages of a scanned document not in its text, when the
   *  library read it in part: how many pages it has, how many were not
   *  read, and a sentence saying which and why. */
  pagesNotRead?: { pages: number; unread: number; said: string }
  /** Why the Indexed text is not the file's as it is, when the index is
   *  the reason: indexing now, the file is newer than the index (shown
   *  with no text, or above the older text), or no index yet. A library
   *  on another system says when its last pass was (indexedAt, ISO); one
   *  on this computer how often its background sync runs (seconds, 0 when
   *  paused) and what indexes the change at once. */
  index?: { state: 'indexing' }
    | { state: 'newer'; indexedAt: string }
    | { state: 'newer'; syncEvery: number; catchUp: 'sync' | 'rebuild' }
    | { state: 'unindexed'; catchUp: 'sync' | 'rebuild' }
}

/** A search's scope and refined fields (refine.ts on the server). */
/** `signal` stops the search: the server stops every library's query. */
export interface SearchOpts { library?: string; name?: string; text?: string; match?: 'any' | 'all'; signal?: AbortSignal }

export interface SearchHit {
  path: string
  name: string
  size: number
  mtime: number
  snippet: string
  mode: 'fts' | 'name' | 'path' | 'vector'
  /** Every way it was found, most exact first. */
  kinds?: ('fts' | 'name' | 'path' | 'vector')[]
  tags?: string[]
  /** The library the hit is in, for a search over several. */
  library?: { id: string; label: string }
}

/** One library's line in statistics over all libraries. */
export interface LibraryStats { id: string; label: string; site: string | null; writable: boolean; available: boolean; files?: number; dirs?: number; totalBytes?: number; error?: string }

/** The index's status, one answer for every view that shows indexing
 *  (GET /api/index/status; server/src/indexing.ts). */
/** The sync's walk of the folder while it runs: folders read so far, and
 *  when it began. The total is not known until it ends. */
/** A look for changes under way. Someone who does not administer the Studio,
 *  while the shared library follows its folders' permissions, is told only
 *  that one runs: no count, no time. */
export interface IndexScan { folders: number | null; since: string | null }

/** What a pass over the index found: how many of its folders let in someone
 *  their own folder in the library does not (open), are kept to the Studio's
 *  account (closed), or let in fewer than they could (narrowed). */
export interface IndexAccessReport {
  folders: number; open: number; closed: number; narrowed: number; unlisted?: number; examples?: string[]; modesOnly?: boolean
  /** Folders of the library not everyone may open, and the first few with who may. */
  restricted?: number; shut?: { path: string; users?: string[]; groups?: string[] }[]
}
export interface IndexAccess {
  /** on: the choice saved. state: whether the index in use follows the
   *  folders' permissions (a choice saved is in use from the next start);
   *  unknown, why that is not known. restarts: the Studio restarts itself. */
  state?: 'off' | 'on' | 'notKnown'; inUse?: boolean; unknown?: string; restarts?: boolean
  /** Where it cannot restart itself: how it is restarted by hand. */
  restartBy?: 'workflow' | 'server' | ''
  on: boolean; why?: string; place?: string; tree: string; reached?: string; at?: string; by?: string; moved?: boolean; failed?: string; byHand?: boolean; rereading?: number; report?: IndexAccessReport
  /** Not known: the trees it may concern, each closed to other accounts;
   *  unread, the choice itself cannot be read. */
  closed?: string[]; unread?: boolean
  /** A choice made for another main folder: off for this one. */
  other?: { root: string; tree?: string }
  /** The launch asks for it (STUDIO_FOLDER_PERMISSIONS=required): off only
   *  once an administrator turns it off. */
  required?: boolean
  /** Not known, as: the setting was on and is gone from the Studio's data
   *  folder (lost); the library looks moved from movedFrom; the index's
   *  place is not there (placeMissing); or the index is being built again
   *  whole (rebuild). canTurnOn: it can be turned on all the same. */
  lost?: boolean; movedFrom?: string; placeMissing?: boolean; rebuild?: boolean; canTurnOn?: boolean
  /** Records of this library at this INDEX_BASE's path and main folder on
   *  another disk, with no choice here: a warning each, first, which a
   *  choice of off ends (keepIndexAccessOff). */
  diskGone?: string[]
  /** A start with no notes of the index's databases is looking in every
   *  one for what GUFI's rollup writes; only administrators open the
   *  library until it is done. */
  looking?: string
  /** An index turned off whose place is not there now: removed once it is. */
  awaited?: string
  /** Where there is a choice: why its second record, outside the Studio's
   *  data, could not be read or written again at start. The choice still
   *  decides; this is for the administrator to put right. */
  recordWhy?: string
  /** While it is on: why people's own accounts have no GUFI to run on the
   *  index; and what the read as the administrator who turned it on said
   *  once its tree was in use, where it failed. Neither closes anything. */
  gufi?: string; inUseCheck?: string
  /** That read waits for the own ACTIVATE key of the administrator named,
   *  which comes back with their next request after a restart. */
  inUseWaits?: string
  /** The one it waits for is the administrator asking; inUseReading, their
   *  key is back and the read runs now, as the one named. */
  inUseWaitsYou?: boolean; inUseReading?: string
  /** A change of the setting is being built: what was chosen. It is saved,
   *  and in use from the next start, once it is built. */
  changing?: 'on' | 'off'
  /** Records of this library made for another INDEX_BASE: they decide
   *  nothing here, and are lines for the administrator. */
  elsewhere?: string[] }
export interface IndexAccessCheck {
  place?: string; tree: string; reached?: string; report?: IndexAccessReport; /** Bytes of the index in use. */ size?: number
  /** The place's file system, and where it is mounted; goes, where that
   *  disk goes with the container or the machine, what that means. */
  fileSystem?: string; goes?: string
  /** The bytes of the copy of GUFI every account runs, made beside the
   *  tree, counted in size. */
  gufiCopy?: number
  /** Why the setting's record outside the Studio's data cannot be written:
   *  turning it on is refused then. */
  recordWhy?: string
  /** The moved check: folders that keep some accounts out in the tree the
   *  choice names and in the library now, and, where the first is above 0
   *  and the second 0, the sentence that says so: building it again then
   *  needs a second yes. */
  closedBefore?: number; closedNow?: number; opens?: string
  /** Files narrower than their folder, in that tree and in the library now. */
  narrowBefore?: number; narrowNow?: number
  /** INDEX_BASE is on a disk of its own and the launch does not require
   *  the setting: what a start without that disk does. Turning it on then
   *  needs a second yes. */
  mount?: string
  /** Why the administrator cannot read the library as themselves. */
  readCheck?: string
  /** Why the Studio's GUFI programs, their folders or their loader could
   *  be changed by another account: it is not turned on then. */
  gufiWhy?: string
}
export interface IndexAccessRecheck { state: 'off' | 'on' | 'notKnown'; why?: string; restarts?: boolean; restartBy?: 'workflow' | 'server' | '' }

export interface IndexStatus {
  /** The sync's walk of the folder, while it runs. */
  scan?: IndexScan | null
  /** An index job is running or waiting. */
  running: boolean
  lastSweepAt: string | null
  lastSweepMs: number | null
  lastChanges: string[]
  lastError: string | null
  sweepIntervalSec: number
  job?: IndexJob | null
  queued?: { id: number; kind: IndexJob['kind']; label: string }[]
  last?: IndexJob | null
  lastBuild?: IndexJob | null
  runs?: IndexJob[]
  /** How many times the main folder's index has changed since the server
   *  started: a job, a re-index after a transfer or an upload, a sync. */
  changes?: number
  /** By library id, a number that differs once files or labels in it were
   *  changed: here, in a chat, by a transfer or in another tab. Only the
   *  libraries changed since the server started. */
  writes?: Record<string, number>
  indexed?: boolean
  incomplete?: boolean
  threads?: number
  folder?: string
  indexDir?: string
  /** The index log, for those who may read it: the administrators, where people sign in. */
  log?: { path: string; bytes: number; reveal: boolean }
  /** The main folder's scanned documents read in part; null for none, or before the first look at its cache ends. */
  pagesNotRead?: PagesNotRead | null
}

export interface IndexPhase {
  id: 'names' | 'documents' | 'text' | 'meaning'
  label: string
  state: 'pending' | 'running' | 'done' | 'skipped' | 'failed'
  done: number
  total: number
  unit: string
  step: string | null
  ms: number | null
  note: string | null
}

/** A format and what reads it on this host (GET /api/index/extractors). */
export interface FormatReadiness { formats: string; readers: string[]; ok: boolean; note: string }
export interface ExtractorInfo { name: string; available: boolean; covers: string; note: string; optional: boolean }
/** A tool this machine lacks: what it would add, and the install command here
 *  (or, without one, where to start). The Studio shows these and runs none. */
export interface InstallItem { name: string; adds: string; command: string | null; link: string | null }
export interface InstallInfo { platform: string; brew: string | null; apt: boolean; items: InstallItem[] }
export interface ReadersReport { extractors: ExtractorInfo[]; formats: FormatReadiness[]; missing: FormatReadiness[]; install?: InstallInfo }

export interface IndexSettings {
  threads: number | null
  /** How deep the main folder is indexed; documents, ocr and meaning follow it. */
  depth: IndexDepth
  documents: boolean
  pdfReader: 'auto' | 'pdftotext' | 'pypdf'
  ocr: boolean
  imageDescriptions: boolean
  legacyOffice: boolean
  meaning: MeaningLevel
  /** Standard embeds the first 256 tokens of each passage, faster the first 128. */
  meaningSpeed: 'standard' | 'faster'
  /** The endpoint model search by meaning embeds with; absent or empty is
   *  the Studio's own offline MiniLM. */
  embedModel?: string
}
/** The embedding endpoint set up under Settings, Indexing, Embedding model
 *  (GET /api/embed/endpoint). The key never comes back, only its last four. */
export interface EmbedEndpoint {
  baseUrl: string
  models: string[]
  /** The model's input limit in characters, when the server reports none
   *  and it was set here. */
  maxChars?: number
  last4?: string
  hasKey: boolean
  source: 'stored' | 'env' | 'none'
  addedAt?: string
  /** Whether the embedding endpoint preview is on (Settings, Feature previews). */
  preview?: boolean
}
/** The input limit an endpoint's server reports for a model: tokens as it
 *  says, and the characters the window uses (conservatively, 3 a token). */
export interface EmbedInputLimit { tokens: number; chars: number; from: string }
export interface IndexSettingsInfo {
  settings: IndexSettings
  /** A file of what is indexed is there but cannot be read: which and
   *  why. Nothing is indexed until it can be read. */
  unread?: string
  defaults: IndexSettings
  single: boolean
  cpus: number
  threads: number
  readers: ReadersReport
  ai: { enabled: boolean; visionModel: string }
  /** The endpoint in force, and the models a library may choose. */
  embed?: EmbedEndpoint
  location: { current: string; default: string; folder: string; canChange: boolean; saved: string
    /** The Studio's own folders under home on the cloud cluster it runs on:
     *  the workflow's input for each, and where to move it. storage is the
     *  account's folder under /shared there, '' for none. */
    cloudHome?: { storage: string; moves: { field: string; from: string; to: string }[] } | null }
}

/** One sheet of a workbook for the grid, with the workbook's sheets
 *  (GET /api/kb/sheet). */
export type WorkbookSheet = GridSheetData & { sheets: { name: string; hidden?: boolean }[]; index: number }

/** A library on another system connected without the folder of its files
 *  (an error's sourceFolder): its id, and whether the reader may name that
 *  folder on its card (Settings, Indexing, Libraries, Originals via). */
export interface SourceFolder { library: string; set: boolean }

/** `auto`: a read the page makes by itself (AUTO_REQUEST), which tries no
 *  computer that refused the sign-in. */
async function getJson<T>(url: string, signal?: AbortSignal, auto = false): Promise<T> {
  const at = withLibrary(url)
  // Reads that many parts ask for as they mount: those under way at once
  // share one request (sharedRead.ts).
  const res = !signal && sharesReads(url) ? await readAnswer(at).then(a => new Response(a.text, { status: a.status })) : await fetch(at, { headers: auto ? AUTO_REQUEST : OWN_REQUEST, ...(signal ? { signal } : {}) })
  if (!res.ok) {
    // The server's own sentence where it gave one, such as why a search's
    // text cannot be read.
    const body = await res.json().catch(() => null) as { error?: string; folderPermissions?: boolean; restarted?: boolean; synced?: boolean; sourceFolder?: SourceFolder } | null
    // folderPermissions: refused by the shared library's folder permissions.
    // restarted: a job of the Studio's from before it restarted; synced,
    // for an index job's, that the background sync takes up what it left.
    // sourceFolder: a library whose folder is not known, whose card names it.
    throw Object.assign(new Error(body?.error ?? `${url}: ${res.status}`), { status: res.status, folderPermissions: body?.folderPermissions === true, restarted: body?.restarted === true, synced: body?.synced === true, sourceFolder: body?.sourceFolder })
  }
  return res.json() as Promise<T>
}

async function postJson<T>(url: string, body: unknown, routed = false): Promise<T> {
  const res = await fetch(url, {
    method: 'POST',
    headers: { ...OWN_REQUEST, 'Content-Type': 'application/json' },
    body: JSON.stringify(body && typeof body === 'object' && !routed ? withLib(body as object) : body),
  })
  const data = await res.json().catch(() => ({}))
  noticeRefusal(res.status, (data as { error?: string }).error)
  if (!res.ok) throw failure(res.status, data, url)
  return data as T
}

async function putJson<T>(url: string, body: unknown): Promise<T> {
  const res = await fetch(url, {
    method: 'PUT',
    headers: { ...OWN_REQUEST, 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
  const data = await res.json().catch(() => ({}))
  noticeRefusal(res.status, (data as { error?: string }).error)
  if (!res.ok) throw failure(res.status, data, url)
  return data as T
}

/** A request of an upload that failed: `status` is 0 when it got no answer. */
export class UploadError extends Error {
  constructor(message: string, readonly status: number) { super(message) }
}

/** How long a part may go with nothing sent and no answer. A part that has
 *  been sent waits for the library's host to write it. */
const PART_STALL_MS = 180_000

/** Waits before a failed file is asked to be removed again. */
const DROP_WAITS = [5_000, 10_000, 30_000, ...Array<number>(28).fill(60_000)]

async function uploadCall<T>(url: string, init: RequestInit): Promise<T> {
  let res: Response
  try {
    res = await fetch(url, init)
  } catch (e) {
    if ((e as Error).name === 'AbortError') throw e
    throw new UploadError('connection failed', 0)
  }
  return uploadAnswer<T>(res.status, await res.text().catch(() => ''))
}

/** What an upload's request answered. A part that took long to write began
 *  its answer before it was done, so its body says if that failed; and a page
 *  in place of the answer is a sign-in or a proxy's error. */
export function uploadAnswer<T>(status: number, text: string): T {
  let data: any = null
  try { data = JSON.parse(text) } catch { /* not the Studio's answer, or cut short */ }
  const ok = status >= 200 && status < 300
  if (ok && data && data.error === undefined) return data as T
  noticeRefusal(ok ? data?.status ?? 502 : status, data?.error)
  throw new UploadError(data?.error ?? `upload: ${status}`, ok ? data?.status ?? 502 : status)
}

/** Where an upload into dir goes: the query its requests carry, the paths it
 *  answers with as the tree shows them, and its index pass. Taken when the
 *  person adds the files, so a library chosen while they go up changes nothing. */
export interface UploadTarget { query: string; back: (path: string) => string; index: { path: string; library?: string } }

export const api = {
  uploadTarget: (dir: string): UploadTarget => {
    const url = withLibrary(`/api/kb/upload?dir=${encodeURIComponent(dir)}`)
    const t = current === ALL ? splitLibraryPath(dir) : null
    const id = t?.id ?? current
    return { query: url.slice(url.indexOf('?')), back: prefixFor(dir), index: { path: t?.rel ?? dir, ...(id === PRIMARY ? {} : { library: id }) } }
  },
  /** `auto` for a read the page makes by itself (a folder read again after
   *  a change), not one a person asked for. */
  /** A listing or a file read says its library answered (tellAnswered). */
  tree: (path: string, hidden = false, auto = false) => getJson<{ entries: KbEntry[] }>(`/api/kb/tree?path=${encodeURIComponent(path)}${hidden ? '&hidden=1' : ''}`, undefined, auto)
    .then(r => { tellAnswered([libraryOf(path)]); return r }),
  /** `auto` for a look the page makes by itself (the window back, a change). */
  file: (path: string, auto = false) => getJson<FileContent>(`/api/kb/file?path=${encodeURIComponent(path)}`, undefined, auto)
    .then(r => { tellAnswered([libraryOf(path)]); return r }),
  downloadUrl: (path: string) => withLibrary(`/api/kb/download?path=${encodeURIComponent(path)}`),
  /** Lists several picked items for one download (POST
   *  /api/kb/download-items); the answer is read by libraryDownload.ts. */
  listDownload: (paths: string[]) => fetch('/api/kb/download-items', {
    method: 'POST',
    headers: { ...OWN_REQUEST, 'Content-Type': 'application/json' },
    body: JSON.stringify(withLib({ paths })),
  }),
  rawUrl: (path: string, version?: number) => withLibrary(`/api/kb/raw?path=${encodeURIComponent(path)}${version ? `&v=${version}` : ''}`),
  pdfUrl: (path: string) => withLibrary(`/api/kb/pdf?path=${encodeURIComponent(path)}`),
  deleteFiles: async (paths: string[]) => {
    const back = prefixFor(paths[0] ?? '')
    const r = await postJson<{ deleted: string[]; skipped: { path: string; reason: string }[]; indexMs: number }>(`/api/kb/delete`, { paths })
    return { ...r, deleted: r.deleted.map(back), skipped: r.skipped.map(x => ({ ...x, path: back(x.path) })) }
  },
  /** Bulk delete as a watchable job. */
  deleteJob: (paths: string[]) => postJson<Job>('/api/kb/delete', { paths, async: true }),
  /** Answers once the file is gone. Its index catches up after, in job
   *  where there is one to watch. A file already gone is a 404. */
  deleteFile: async (path: string) => {
    const res = await fetch(withLibrary(`/api/kb/file?path=${encodeURIComponent(path)}`, 'DELETE'), { method: 'DELETE' })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) throw failure(res.status, data, 'delete')
    return data as { deleted: string; indexMs: number; reindexing?: boolean; job?: Job }
  },
  deleteDir: async (path: string) => {
    const res = await fetch(withLibrary(`/api/kb/dir?path=${encodeURIComponent(path)}`, 'DELETE'), { method: 'DELETE' })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) throw failure(res.status, data, 'delete')
    return data as { deleted: string }
  },
  deleteDirJob: async (path: string) => {
    const res = await fetch(withLibrary(`/api/kb/dir?path=${encodeURIComponent(path)}&async=1`, 'DELETE'), { method: 'DELETE' })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) throw failure(res.status, data, 'delete')
    return data as Job
  },
  stats: () => getJson<{ available: boolean; files?: number; dirs?: number; totalBytes?: number; libraries?: LibraryStats[]; nested?: string }>(`/api/kb/stats`),
  /** The single search box's `q`, or a refined search's name, text and
   *  match; `library` is the page's scope ("all", an id, or ids with commas).
   *  `notes` are the lines search_kb's answer has too: files listed by
   *  meaning where none holds the words, and an excluded number. */
  search: (q: string, tags?: string[], limit = 50, opts: SearchOpts = {}) => {
    const params = new URLSearchParams({ limit: String(limit) })
    if (q) params.set('q', q)
    if (opts.name) params.set('name', opts.name)
    if (opts.text) params.set('text', opts.text)
    if (opts.match && (opts.name || opts.text)) params.set('match', opts.match)
    if (tags?.length) params.set('tags', tags.join(','))
    if (opts.library) params.set('library', opts.library)
    return getJson<{ hits: SearchHit[]; error?: string; gufi?: GufiCommand[]; slow?: string[]; omitted?: Omission[]; searched?: string[]; lastSearch?: LastSearches; notes?: string[] }>(`/api/search?${params}`, opts.signal)
      .then(r => { tellLastSearch(r.lastSearch); return r })
  },
  health: () => getJson<{ ok: boolean; gufi: boolean }>(`/healthz`),
  /** A text file's whole text, to edit, with its version. */
  /** `auto` for a look the page makes by itself (the file changed elsewhere). */
  textFile: (path: string, auto = false) => getJson<{ path: string; content: string; version: string; size: number }>(`/api/kb/text?path=${encodeURIComponent(path)}`, undefined, auto),
  /** Writes a text file over the version named, or makes a new one (NO_BASE).
   *  Refused with a TextConflict rather than written over something else. */
  saveText: async (path: string, text: string, base: string): Promise<TextSaved> => {
    const res = await fetch(withLibrary(`/api/kb/text?path=${encodeURIComponent(path)}&base=${base}`, 'PUT'), {
      method: 'PUT', headers: { 'Content-Type': 'text/plain; charset=utf-8' }, body: text,
    })
    const d = await res.json().catch(() => ({})) as Partial<TextSaved> & { error?: string; conflict?: 'changed' | 'missing' | 'exists' }
    if (res.status === 409 && d.conflict) throw new TextConflict(d.conflict, d.error ?? 'the file was not saved', d.version)
    noticeRefusal(res.status, d.error)
    if (!res.ok) throw failure(res.status, d, 'save')
    if (typeof d.path !== 'string') throw Object.assign(new Error(d.error ?? `save: ${res.status}`), { status: res.status })
    return { ...(d as TextSaved), path: prefixFor(path)(d.path) }
  },
  mkdir: async (path: string) => {
    const r = await postJson<{ created: string }>(`/api/kb/mkdir`, { path })
    return { ...r, created: prefixFor(path)(r.created) }
  },
  tagVocabulary: () => getJson<{ tags: { tag: string; count: number }[] }>(`/api/tags`),
  /** `stored`: on the files (the main library), or kept by the Studio for a
   *  library whose files it does not write. */
  tagsFor: (path: string, auto = false, library?: string) => getJson<{ own: string[]; inherited: string[]; stored?: 'files' | 'studio' }>(`/api/kb/tags?path=${encodeURIComponent(path)}${library ? `&library=${encodeURIComponent(library)}` : ''}`, undefined, auto),
  applyTags: (paths: string[], add: string[], remove: string[]) =>
    postJson<{ updated: Record<string, string[]>; stored?: 'files' | 'studio' }>(`/api/kb/tags`, { paths, add, remove }),
  /** applyTags for items that each name their library, whichever library is
   *  open. `updated` is by `<library>/<path>`. */
  applyTagsIn: async (items: { library: string; path: string }[], add: string[], remove: string[]) => {
    const one = items.every(it => it.library === items[0].library) ? items[0].library : ''
    const at = (it: { library: string; path: string }) => `${it.library}/${it.path}`
    const r = await postJson<{ updated: Record<string, string[]>; stored?: 'files' | 'studio' }>(`/api/kb/tags`,
      { library: one || ALL, paths: items.map(it => (one ? it.path : at(it))), add, remove }, true)
    return one ? { ...r, updated: Object.fromEntries(Object.entries(r.updated ?? {}).map(([p, t]) => [`${one}/${p}`, t])) } : r
  },
  /** A Word, PowerPoint or Excel file's slides, paragraphs, tables and
   *  sheets, read without LibreOffice. */
  officePreview: (path: string) => getJson<OfficeOutline>(`/api/kb/office-preview?path=${encodeURIComponent(path)}`),
  sheet: (path: string, sheet?: number) => getJson<WorkbookSheet>(`/api/kb/sheet?path=${encodeURIComponent(path)}${sheet !== undefined ? `&sheet=${sheet}` : ''}`),
  officeMediaUrl: (path: string, name: string) => withLibrary(`/api/kb/office-media?path=${encodeURIComponent(path)}&name=${encodeURIComponent(name)}`),
  // version (the file's mtime) makes a rewritten file's pages new URLs: a
  // page keeps an image it already holds for a URL whatever the headers say.
  pdfPageUrl: (path: string, page: number, version?: number) => withLibrary(`/api/kb/pdf-page?path=${encodeURIComponent(path)}&page=${page}${version ? `&v=${version}` : ''}`),
  indexStatus: () => getJson<IndexStatus>(`/api/index/status`),
  // A sync is of the main library's index, whatever library the switcher
  // shows, so it names none: the chosen library's access is no part of it.
  sweepNow: () => postJson<{ changed: string[] }>(`/api/index/sweep`, {}, true),
  uploadUrl: async (url: string, dir: string) => {
    const r = await postJson<{ saved: string[]; indexMs: number }>(`/api/kb/upload-url`, { url, dir })
    return { ...r, saved: r.saved.map(prefixFor(dir)) }
  },
  uploadFiles: async (
    files: (File | { file: File; rel: string })[],
    dir: string,
    opts: { deferIndex?: boolean; onBytes?: (sent: number) => void; signal?: AbortSignal; to?: UploadTarget } = {},
  ) => {
    const { query, back } = opts.to ?? api.uploadTarget(dir)
    // Where each file goes is said apart from the file: a part's filename
    // reaches the server as a bare name, whatever folders it was sent with.
    const form = new FormData()
    form.append('paths', JSON.stringify(files.map(f => (f instanceof File ? f.name : f.rel))))
    for (const f of files) form.append('file', f instanceof File ? f : f.file)
    const url = `/api/kb/upload${query}${opts.deferIndex ? '&index=0' : ''}`
    // XHR rather than fetch: only XHR reports how much of the body has gone
    // out, which is what makes a large upload legible while it runs.
    return await new Promise<UploadResult>((resolve, reject) => {
      const xhr = new XMLHttpRequest()
      xhr.open('POST', url)
      // Cancelling stops the transfer mid-batch; whatever already reached
      // the server stays, which the panel says out loud.
      if (opts.signal) {
        if (opts.signal.aborted) { xhr.abort(); return reject(new DOMException('cancelled', 'AbortError')) }
        opts.signal.addEventListener('abort', () => xhr.abort(), { once: true })
      }
      xhr.onabort = () => reject(new DOMException('cancelled', 'AbortError'))
      xhr.upload.onprogress = e => { if (e.lengthComputable) opts.onBytes?.(e.loaded) }
      xhr.onload = () => {
        let data: any = {}
        try { data = JSON.parse(xhr.responseText) } catch { /* non-JSON error body */ }
        if (xhr.status < 200 || xhr.status >= 300) return reject(new Error(data.error ?? `upload: ${xhr.status}`))
        resolve({ ...data, saved: (Array.isArray(data.saved) ? data.saved : []).map(back) } as UploadResult)
      }
      xhr.onerror = () => reject(new Error('upload: connection failed'))
      xhr.ontimeout = () => reject(new Error('upload: timed out'))
      xhr.send(form)
    })
  },

  /** Begins a large file, which goes up in parts of `part` bytes. */
  startParts: (rel: string, size: number, to: UploadTarget, signal?: AbortSignal) =>
    uploadCall<{ id: string; part: number; parts: number; path: string }>(`/api/kb/upload-parts${to.query}`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ path: rel, size }), signal,
    }),
  /** One part of a large file, as the body itself. Ends with an error when
   *  nothing has moved for a while, so it can be sent again. */
  sendPart: (id: string, n: number, body: Blob, opts: { onBytes?: (sent: number) => void; signal?: AbortSignal } = {}) =>
    new Promise<void>((resolve, reject) => {
      const xhr = new XMLHttpRequest()
      let stalled: ReturnType<typeof setTimeout> | undefined
      const alive = () => {
        clearTimeout(stalled)
        stalled = setTimeout(() => { reject(new UploadError('nothing was sent for a while', 0)); xhr.abort() }, PART_STALL_MS)
      }
      const cancel = () => xhr.abort()
      if (opts.signal?.aborted) return reject(new DOMException('cancelled', 'AbortError'))
      opts.signal?.addEventListener('abort', cancel, { once: true })
      xhr.onloadend = () => { clearTimeout(stalled); opts.signal?.removeEventListener('abort', cancel) }
      xhr.onabort = () => reject(new DOMException('cancelled', 'AbortError'))
      xhr.upload.onprogress = e => { alive(); opts.onBytes?.(e.loaded) }
      xhr.onprogress = alive
      xhr.onload = () => {
        try { uploadAnswer(xhr.status, xhr.responseText); resolve() } catch (e) { reject(e as Error) }
      }
      xhr.onerror = () => reject(new UploadError('connection failed', 0))
      xhr.open('PUT', `/api/kb/upload-parts/${id}/${n}`)
      xhr.setRequestHeader('Content-Type', 'application/octet-stream')
      alive()
      xhr.send(body)
    }),
  /** One part of a file the desktop window listed, which the window sends. */
  sendListedPart: (id: string, n: number, linked: string, offset: number, length: number, signal?: AbortSignal) =>
    uploadCall<unknown>('/__shell/dropped-part', {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, signal,
      body: JSON.stringify({ upload: id, part: n, file: linked, offset, length }),
    }),
  finishParts: async (id: string, to: UploadTarget, signal?: AbortSignal) => {
    const data = await uploadCall<UploadResult>(`/api/kb/upload-parts/${id}/finish`, { method: 'POST', signal })
    return { ...data, saved: (Array.isArray(data.saved) ? data.saved : []).map(to.back) }
  },
  /** Removes what a large file that failed or was cancelled had sent. Goes
   *  out even as the page closes, and again while nothing answers: what cut
   *  the file off may cut this off too. The server does it after 30 minutes. */
  dropParts: (id: string, waits: number[] = DROP_WAITS): Promise<void> =>
    fetch(`/api/kb/upload-parts/${id}`, { method: 'DELETE', keepalive: true }).then(r => r.status < 500, () => false).then(ok => {
      const [wait, ...rest] = waits
      if (!ok && wait !== undefined) setTimeout(() => { void api.dropParts(id, rest) }, wait)
    }),

  /** Files the desktop window listed: the window streams them from disk to
   *  the same upload, and this answers with what the upload answered. */
  sendListed: async (files: { rel: string; linked?: string }[], dir: string, signal?: AbortSignal, to: UploadTarget = api.uploadTarget(dir)) => {
    const res = await fetch('/__shell/dropped-send', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      signal,
      body: JSON.stringify({
        target: `/api/kb/upload${to.query}&index=0`,
        files: files.map(f => ({ id: f.linked, rel: f.rel })),
      }),
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) throw new Error(data.error ?? `upload: ${res.status}`)
    return { ...data, saved: (Array.isArray(data.saved) ? data.saved : []).map(to.back) } as UploadResult
  },

  dirs: () => getJson<{ dirs: string[] }>('/api/kb/dirs'),

  labelSuggestions: async (dir: string, limit = 40) => {
    const r = await postJson<{
      proposals: { path: string; labels: string[]; why: string }[]
      newLabels: string[]
      considered: number
      model: string
    }>('/api/kb/label-suggestions', { dir, limit })
    const back = prefixFor(dir)
    return { ...r, proposals: r.proposals.map(x => ({ ...x, path: back(x.path) })) }
  },

  copyJob: (paths: string[], dest: string) => postJson<Job>('/api/kb/copy', { paths, dest, async: true }),

  rename: async (path: string, name: string) => {
    const r = await postJson<{ renamed: { from: string; to: string } | null; indexMs: number }>('/api/kb/rename', { path, name })
    const back = prefixFor(path)
    // A reply without both names (an older server's for a library on a
    // system gave the new path alone) says nothing was renamed to follow.
    const ok = r.renamed && typeof r.renamed.from === 'string' && typeof r.renamed.to === 'string'
    return { ...r, renamed: ok ? { from: back(r.renamed!.from), to: back(r.renamed!.to) } : null }
  },

  /** Bulk move as a watchable job: the interface polls /api/jobs/<id>. */
  moveJob: (paths: string[], dest: string) =>
    postJson<Job>('/api/kb/move', { paths, dest, async: true }),
  job: (id: number) => getJson<Job>(`/api/jobs/${id}`),

  move: (paths: string[], dest: string) =>
    postJson<{ moved: { from: string; to: string }[]; skipped: { path: string; reason: string }[]; indexMs: number }>(
      '/api/kb/move', { paths, dest }),

  extractors: (fresh = false) => getJson<ReadersReport>(`/api/index/extractors${fresh ? '?fresh=1' : ''}`),
  buildIndex: () => postJson<IndexJob>('/api/index/build', {}),
  stopIndexing: () => postJson<{ stopped: number }>('/api/index/cancel', {}),
  cancelIndexJob: (id: number) => postJson<IndexJob>(`/api/index/job/${id}/cancel`, {}),
  deleteIndex: async () => {
    const res = await fetch('/api/index?confirm=1', { method: 'DELETE' })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) throw new Error((data as { error?: string }).error ?? `${res.status}`)
    return data as IndexJob
  },
  indexLog: async (lines = 400) => {
    const res = await fetch(`/api/index/log?lines=${lines}`)
    if (!res.ok) throw new Error(`/api/index/log: ${res.status}`)
    return res.text()
  },
  revealIndexLog: () => postJson<{ opened: string }>('/api/index/log/reveal', {}),
  /** The lists for all libraries of what is left out (GET /api/index/skip). */
  indexSkip: () => getJson<AllSkipLists>('/api/index/skip'),
  saveIndexSkip: (lists: { dirs?: string[]; types?: string[] }) => sendJson<AllSkipLists>('PUT', '/api/index/skip', lists),
  /** For administrators: links of the main library that lead outside it. */
  libraryLinks: () => getJson<LibraryLinksState>('/api/index/links'),
  saveLibraryLinks: (folders: string[]) => sendJson<LibraryLinksState>('PUT', '/api/index/links', { folders }),
  /** What one library the Studio builds leaves out. */
  librarySkip: (id: string) => getJson<SkipLists>(`/api/libraries/${encodeURIComponent(id)}/skip`),
  /** Lists of its own ({dirs}, {types}), or {follow: true} for the lists for all. */
  saveLibrarySkip: (id: string, change: { dirs?: string[]; types?: string[]; follow?: true }) =>
    sendJson<SkipLists>('PUT', `/api/libraries/${encodeURIComponent(id)}/skip`, change),
  /** The index log's lines about one library, newest last. */
  libraryLog: async (id: string) => {
    const res = await fetch(`/api/libraries/${encodeURIComponent(id)}/log`)
    if (!res.ok) throw new Error(await errorOf(res, 'the library\'s log'))
    return res.text()
  },
  /** One library's text for support: version, system, settings, last build, log lines. */
  librarySupport: async (id: string) => {
    const res = await fetch(`/api/libraries/${encodeURIComponent(id)}/support`)
    if (!res.ok) throw new Error(await errorOf(res, 'the text for support'))
    return res.text()
  },
  indexSettings: () => getJson<IndexSettingsInfo>('/api/index/settings'),
  /** The Studio's memory limit, what it holds now, and what was stopped for it. */
  memory: () => getJson<MemoryInfo>('/api/memory'),
  /** A share ("50%"), an amount ("6G"), "off", or "" for the deployment's. */
  setMemoryLimit: (limit: string) => putJson<MemoryInfo>('/api/memory', { limit }),
  /** The name the person gives a library, or null for the one it had. Its
   *  id, index and everything kept under them stay. */
  renameLibrary: (id: string, name: string | null) =>
    sendJson<{ library: PublicLibrary }>('PUT', `/api/libraries/${encodeURIComponent(id)}/name`, { name }),
  setLibraryDepth: async (id: string, depth: IndexDepth) => {
    const res = await fetch(`/api/libraries/${encodeURIComponent(id)}/depth`, { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ depth }) })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) throw new Error((data as { error?: string }).error ?? `${res.status}`)
    return data as { id: string; depth: IndexDepth; meaning: MeaningLevel }
  },

  /** Read and write (true) or Read only for a library of a folder on this
   *  computer; saved at once. A 409 says why it cannot be written. */
  setLibraryWrite: async (id: string, write: boolean) => {
    const res = await fetch(`/api/libraries/${encodeURIComponent(id)}/write`, { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ write }) })
    const data = await res.json().catch(() => ({}))
    noticeRefusal(res.status, (data as { error?: string }).error)
    if (!res.ok) throw new Error((data as { error?: string }).error ?? `${res.status}`)
    return data as { library: SettingsLibrary }
  },

  saveIndexSettings: async (patch: Partial<IndexSettings>) => {
    const res = await fetch('/api/index/settings', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(patch) })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) throw new Error((data as { error?: string }).error ?? `${res.status}`)
    return data as { settings: IndexSettings; threads: number; readers: ReadersReport }
  },
  /** The embedding endpoint search by meaning uses. */
  embedEndpoint: () => getJson<EmbedEndpoint>('/api/embed/endpoint'),
  saveEmbedEndpoint: (body: { baseUrl: string; key?: string; models: string[]; maxChars?: number }) =>
    putJson<EmbedEndpoint>('/api/embed/endpoint', body),
  clearEmbedEndpoint: () => postJson<EmbedEndpoint>('/api/embed/endpoint/clear', {}, true),
  embedEndpointModels: (body: { baseUrl: string; key?: string }) =>
    postJson<{ models: string[] }>('/api/embed/endpoint/models', body, true),
  testEmbedEndpoint: (body: { baseUrl: string; key?: string; model?: string }) =>
    postJson<{ ok: boolean; model: string; dims: number; inputLimit?: EmbedInputLimit }>('/api/embed/endpoint/test', body, true),
  /** Whether the main library's index takes its folders' permissions; administrators only. */
  indexAccess: () => getJson<IndexAccess>('/api/index/access'),
  checkIndexAccess: (place: string) => postJson<{ check: IndexAccessCheck }>('/api/index/access', { on: true, place }),
  setIndexAccess: (on: boolean, place: string, confirmMount = false) => postJson<{ job: IndexJob | null; moves: boolean; restarts: boolean }>('/api/index/access', confirmMount ? { on, place, confirm: true, confirmMount: true } : { on, place, confirm: true }),
  removeOtherIndexAccess: () => postJson<IndexAccess>('/api/index/access', { removeOther: true }),
  /** Saves a choice of off where diskGone warns: it ends the warning and
   *  touches nothing the record names. */
  keepIndexAccessOff: () => postJson<IndexAccess>('/api/index/access', { keepOff: true }),
  /** The read once the index is in use, again, as the administrator asking. */
  readIndexAccessAgain: () => postJson<IndexAccess>('/api/index/access', { readAgain: true }),
  /** What building it again for the library where it is now would do, as checkIndexAccess. */
  checkMovedIndexAccess: () => postJson<{ from: string; check: IndexAccessCheck }>('/api/index/access', { moved: true }),
  movedIndexAccess: (confirmOpens = false) => postJson<{ job: IndexJob | null; moves: boolean; restarts: boolean }>('/api/index/access', confirmOpens ? { moved: true, confirm: true, confirmOpens: true } : { moved: true, confirm: true }),
  recheckIndexAccess: () => postJson<{ recheck: IndexAccessRecheck }>('/api/index/access', { recheck: true }),
  moveIndex: (path: string) => postJson<{ moved: boolean; restarting: boolean; note?: string; job?: IndexJob }>('/api/index/location', { path }),

  // In All mode the folder's prefix names its library, and a library's top
  // folder (an upload into the library itself) is one to index too, which
  // withLib leaves to All and the server refuses: routed here instead.
  startIndexJob: (dir: string, to?: UploadTarget) => {
    const t = current === ALL ? splitLibraryPath(dir) : null
    return to ? postJson<IndexJob>('/api/index/job', to.index, true) : t
      ? postJson<IndexJob>('/api/index/job', { path: t.rel, ...(t.id === PRIMARY ? {} : { library: t.id }) }, true)
      : postJson<IndexJob>('/api/index/job', { path: dir })
  },
  indexJob: (id: number) => getJson<IndexJob>(`/api/index/job/${id}`),
  /** `canBuild`: libraries can be built from folders on this computer. */
  /** `bucketEndpoints`: what a bucket's endpoint is chosen from, where people
   *  sign in and the administrator lists any. */
  libraries: () => getJson<{ libraries: SettingsLibrary[]; canBuild?: boolean; buckets?: boolean; bucketEndpoints?: string[] }>('/api/libraries'),
  /** `ssh`: libraries over ssh are offered; `pw`: over pw ssh, usable now;
   *  `pwOffered`: pw ssh is shown as a choice, with `pwWhy` saying why it
   *  cannot be used yet; `workflow`: building on a cluster through the
   *  platform's index workflow. */
  userLibraries: () => getJson<{ libraries: UserLibrary[]; available: boolean; ssh?: boolean; pw?: boolean; pwOffered?: boolean; pwWhy?: string | null; workflow?: boolean }>('/api/user-libraries'),
  rebuildLibrary: (id: string) => postJson<{ library: SettingsLibrary; job?: IndexJob | null }>(`/api/libraries/${encodeURIComponent(id)}/rebuild`, {}),
  /** Whether a library of a folder here downloads and reads its online only files; on, it is built again. */
  setLibraryDownload: (id: string, download: boolean) =>
    sendJson<{ library: SettingsLibrary }>('PUT', `/api/libraries/${encodeURIComponent(id)}/download`, { download }),
  /** A folder or file of the current library, described from its index. */
  /** `auto` for a read the page makes by itself (again after a change). */
  details: async (path: string, count = false, auto = false): Promise<EntryDetails> => {
    const res = await fetch(withLibrary(`/api/kb/details?path=${encodeURIComponent(path)}${count ? '&count=1' : ''}`), auto ? { headers: AUTO_REQUEST } : undefined)
    const data = await res.json().catch(() => ({}))
    if (!res.ok) throw new Error((data as { error?: string }).error ?? `details: ${res.status}`)
    return data as EntryDetails
  },
  addUserLibrary: (body: { site: string; sourceDir: string; label?: string; scheduler?: { partition: string; account?: string } | null }) =>
    postJson<UserLibrary>('/api/user-libraries', body),
  /** Where a library would move to, off a home that can be lost; index
   *  null where it stays. */
  movePlan: (id: string, auto = false) => getJson<MovePlan>(`/api/user-libraries/${encodeURIComponent(id)}/move`, undefined, auto),
  moveUserLibrary: (id: string) => postJson<UserLibrary>(`/api/user-libraries/${encodeURIComponent(id)}/move`, {}),
  /** The viewer knows the folder a library moved from can be deleted. */
  forgetOldFolder: (id: string) => postJson<UserLibrary>(`/api/user-libraries/${encodeURIComponent(id)}/old-folder`, {}),
  /** The count in use on the library's computer; it asks no computer.
   *  auto: the page reads it by itself, as the card is drawn. */
  computerThreads: (id: string, auto = false) => getJson<ComputerThreads>(`/api/user-libraries/${encodeURIComponent(id)}/threads`, undefined, auto),
  /** Keeps a count for the library's computer; null takes it back. */
  setComputerThreads: (id: string, threads: number | null) =>
    putJson<ComputerThreads>(`/api/user-libraries/${encodeURIComponent(id)}/threads`, { threads }),
  refreshUserLibrary: (id: string) => postJson<UserLibrary>(`/api/user-libraries/${encodeURIComponent(id)}/refresh`, {}),
  /** Check on the card of a library on another computer: its computer is
   *  asked again, as something the person did, and nothing changes. A 502
   *  says why it could not be asked, in the card's words. */
  checkUserLibrary: (id: string) => postJson<{ id: string; gone?: LibraryGone[] }>(`/api/user-libraries/${encodeURIComponent(id)}/check`, {}),
  /** Opens the ssh connections to the hosts of the viewer's libraries, so a
   *  search or query that follows does not wait for the login. */
  /** By itself, as the Library opens: it tries no computer that refused
   *  the sign-in (AUTO_REQUEST). */
  warmUserLibraries: async (): Promise<{ hosts: number }> => {
    const res = await fetch('/api/user-libraries/warm', { method: 'POST', headers: { ...AUTO_REQUEST, 'Content-Type': 'application/json' }, body: '{}' })
    if (!res.ok) throw new Error(`warm ${res.status}`)
    return await res.json() as { hosts: number }
  },
  /** Takes a library off the list; with deleteIndex, deletes the index the
   *  Studio built there first, and says what became of its folder. */
  removeUserLibrary: async (id: string, deleteIndex = false): Promise<{ index?: 'deleted' | 'kept' | 'gone' }> => {
    const r = await fetch(`/api/user-libraries/${encodeURIComponent(id)}${deleteIndex ? '?index=1' : ''}`, { method: 'DELETE' })
    const body = (await r.json().catch(() => ({}))) as { error?: string; index?: 'deleted' | 'kept' | 'gone' }
    if (!r.ok) throw new Error(body.error ?? `${r.status}`)
    return body
  },
  /** Whether a cluster (the Studio's own where none is named) is a cloud
   *  cluster, where home is deleted with it, and the storage that outlives it. */
  cloudHome: (cluster?: string, auto = false) => getJson<CloudHome>(`/api/user-libraries/cloud-home${cluster ? `?cluster=${encodeURIComponent(cluster)}` : ''}`, undefined, auto),
  /** fresh: looked at again, not the server's copy of a moment ago. A
   *  system that could not be asked is not asked again for that, only for
   *  try (libraries whose Check passed or whose search went through). */
  libraryGone: (fresh = false, also: { try?: readonly string[] } = {}) => {
    const q = [fresh && 'fresh=1', also.try?.length && `try=${also.try.map(encodeURIComponent).join(',')}`].filter(Boolean)
    return getJson<{ gone: LibraryGone[] }>(`/api/user-libraries/there${q.length ? `?${q.join('&')}` : ''}`)
  },
  /** What the Studio already knows of them: it asks none of their
   *  computers (server-go/internal/userlibs/known.go). */
  librariesKnown: () => getJson<LibrariesKnown>('/api/user-libraries/known'),
  agentSites: () => getJson<{ sites: { name: string; kind: 'local' | 'cluster'; type?: string }[] }>('/api/agent-sites'),
  /** The systems pw ssh reaches, running first; or why it cannot be used,
   *  or why the list could not be had. */
  pwSystems: () => getJson<PwSystems>('/api/user-libraries/pw/systems'),
  sshHosts: () => getJson<{ hosts: string[] }>('/api/user-libraries/ssh/hosts'),
  /** The folder My library goes in by default on a cluster. */
  spaceFolder: (cluster: string, auto = false) => getJson<{ folder: string }>(`/api/user-libraries/space/folder?cluster=${encodeURIComponent(cluster)}`, undefined, auto),
  spaceStatus: (auto = false) => getJson<SpaceStatus>('/api/user-libraries/space', undefined, auto),
  addSpace: (body: SpaceAsk & { label?: string; depth?: IndexDepth; create?: boolean; myLibrary?: boolean; share?: { kind: FolderShare['kind']; name?: string; access: FolderShare['access'] } }) =>
    sendJson<UserLibrary>('POST', '/api/user-libraries/space', body),
  /** The people and groups of the cluster a share is on, listed there as
   *  the viewer: by a space's library id, or a cluster's name for a space
   *  not made yet. */
  shareNames: (by: { library: string } | { cluster: string }) =>
    sendJson<ShareNames>('GET', `/api/user-libraries/share-names?${'library' in by ? `library=${encodeURIComponent(by.library)}` : `cluster=${encodeURIComponent(by.cluster)}`}`),
  spaceShares: (id: string, auto = false) =>
    sendJson<{ shares: FolderShare[]; acl: boolean; fs: string; account: string }>('GET', `/api/user-libraries/${encodeURIComponent(id)}/shares`, undefined, auto),
  addShare: (id: string, body: { path: string; kind: FolderShare['kind']; name?: string; access: FolderShare['access'] }) =>
    sendJson<FolderShare>('POST', `/api/user-libraries/${encodeURIComponent(id)}/shares`, body),
  removeShare: (id: string, share: string) =>
    sendJson<{ ok: boolean }>('DELETE', `/api/user-libraries/${encodeURIComponent(id)}/shares/${encodeURIComponent(share)}`),
  sharedWithMe: (auto = false) => sendJson<{ shares: FolderShare[]; account?: string; why?: string; unreached?: { site: string; name: string; why: string }[] }>('GET', '/api/user-libraries/shared-with-me', undefined, auto),
  addShared: (share: string, body: { depth?: IndexDepth }) =>
    sendJson<UserLibrary>('POST', `/api/user-libraries/shared-with-me/${encodeURIComponent(share)}/add`, body),
  platformSignIn: () => sendJson<PlatformSignIn>('GET', '/api/me/platform-sign-in'),
  startPlatformSignIn: () => sendJson<PlatformSignIn>('POST', '/api/me/platform-sign-in', {}),
  cancelPlatformSignIn: () => sendJson<PlatformSignIn>('POST', '/api/me/platform-sign-in/cancel', {}),
  signOutPlatform: () => sendJson<PlatformSignIn>('POST', '/api/me/platform-sign-in/sign-out', {}),
  /** The connection test for the host a library's originals are also read through. */
  testReadThrough: (id: string, body: ReadThroughInput) =>
    postJson<{ ok: boolean; steps: { name: string; ok: boolean; detail: string; warn?: boolean }[] }>(`/api/libraries/${encodeURIComponent(id)}/read-through/test`, body),
  /** Sets that host after its test passes, or clears it with no destination. */
  setReadThrough: async (id: string, body: ReadThroughInput | { destination: '' }) => {
    const res = await fetch(`/api/libraries/${encodeURIComponent(id)}/read-through`, { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) throw new Error((data as { error?: string }).error ?? `${res.status}`)
    return data as { readThrough: ReadThrough | null }
  },
  /** A copy library: look for changes at its location now, in the background. */
  /** empty: the card said the location's folder has no files, and the copy may be emptied. */
  /** Update now: look stands for this press's look, which the copy's state names once it ends (`copyOf.look`). */
  updateCopy: (id: string, empty = false) => postJson<{ library: SettingsLibrary; started: boolean; look?: string }>(`/api/libraries/${encodeURIComponent(id)}/update`, empty ? { empty: true } : {}),
  /** How often a bucket library is listed again, in minutes (0: only when asked). */
  setBucketEvery: async (id: string, every: number) => {
    const res = await fetch(`/api/libraries/${encodeURIComponent(id)}/bucket`, { method: 'PUT', headers: { ...OWN_REQUEST, 'Content-Type': 'application/json' }, body: JSON.stringify({ every }) })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) throw new Error((data as { error?: string }).error ?? `${res.status}`)
    return data as { library: SettingsLibrary }
  },
  /** How often a copy library looks for changes, in minutes (0: only when asked). */
  setCopyEvery: async (id: string, every: number) => {
    const res = await fetch(`/api/libraries/${encodeURIComponent(id)}/copy`, { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ every }) })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) throw new Error((data as { error?: string }).error ?? `${res.status}`)
    return data as { library: SettingsLibrary }
  },
  addLibrary: (def: { id: string; label?: string; indexRoot: string; sourceRoot?: string }) =>
    postJson<{ library: SettingsLibrary }>('/api/libraries', def),
  /** How many objects deleting paths of a bucket library removes; more when
   *  a folder holds over the most counted. */
  bucketCount: async (id: string, paths: string[]): Promise<{ objects: number; more: boolean }> => {
    const q = paths.map(p => `path=${encodeURIComponent(p)}`).join('&')
    return okJSON(await fetch(`/api/libraries/${encodeURIComponent(id)}/bucket/count?${q}`, { headers: OWN_REQUEST }))
  },
  bucketTextEstimate: async (id: string): Promise<BucketTextEstimate> => {
    const res = await fetch(`/api/libraries/${encodeURIComponent(id)}/bucket/text`, { headers: OWN_REQUEST })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) throw new Error((data as { error?: string }).error ?? `${res.status}`)
    return data as BucketTextEstimate
  },
  setBucketEndpoint: async (id: string, endpoint: string) => {
    const res = await fetch(`/api/libraries/${encodeURIComponent(id)}/bucket`, { method: 'PUT', headers: { ...OWN_REQUEST, 'Content-Type': 'application/json' }, body: JSON.stringify({ endpoint }) })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) throw new Error((data as { error?: string }).error ?? `${res.status} ${res.statusText}`)
  },
  /** The viewer's ACTIVATE buckets, or why there are none to choose from. */
  pwBuckets: () => getJson<{ available: boolean; why?: string; buckets: PwBucket[] }>('/api/libraries/buckets'),
  pwBucketFolder: (uri: string, path: string, endpoint = '') =>
    postJson<PwBucketFolder>('/api/libraries/buckets/folders', { uri, path, ...(endpoint ? { endpoint } : {}) }, true),
  setBucketText: async (id: string, text: boolean) => {
    const res = await fetch(`/api/libraries/${encodeURIComponent(id)}/bucket`, { method: 'PUT', headers: { ...OWN_REQUEST, 'Content-Type': 'application/json' }, body: JSON.stringify({ text }) })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) throw new Error((data as { error?: string }).error ?? `${res.status}`)
    return data as { library: SettingsLibrary }
  },
  stopBucketText: async (id: string) => {
    const res = await fetch(`/api/libraries/${encodeURIComponent(id)}/bucket/text/stop`, { method: 'POST', headers: OWN_REQUEST })
    if (!res.ok) throw new Error((await res.json().catch(() => ({}))).error ?? `${res.status}`)
  },
  removeLibrary: async (id: string) => {
    const res = await fetch(`/api/libraries/${encodeURIComponent(id)}`, { method: 'DELETE', headers: OWN_REQUEST })
    if (!res.ok) throw new Error((await res.json().catch(() => ({}))).error ?? `remove: ${res.status}`)
  },
}

// ---- updates ----
// The desktop apps, and a hosted Studio that runs where it can replace
// itself, install updates; a clone is told the version and the command, and
// any other hosted Studio the version and why not.
/** Preview also takes releases published before they are Stable
 *  (docs/UPDATES.md). */
export type UpdateChannel = 'stable' | 'preview'
export interface UpdatePolicy { check: boolean; install: 'manual' | 'auto'; channel: UpdateChannel }
/** A signed release this Studio can install on its channel. */
export interface UpdateVersion { version: string; publishedAt: string | null; url: string | null; channel: UpdateChannel; current: boolean; newer: boolean }
/** A copy of the state the updater kept before a change of version. */
export interface StateSnapshot { id: string; from: string; to: string | null; reason: string; format: number; at: string }
/** What installing a picked version would do, from its signed manifest. */
export interface VersionCheck {
  version: string
  older: boolean
  channel: UpdateChannel
  stateFormat: number
  currentFormat: number
  /** That version reads the state as it is. */
  readable: boolean
  /** When it does not: the snapshot it would be given, or null (it cannot be installed). */
  snapshot: StateSnapshot | null
  /** It replaces the whole app, which reopens. */
  requiresRelaunch: boolean
}
/** One pull request's change: its title, and its description as markdown. */
/** `pr` is the first of `prs`, every pull request the entry's heading names
 *  (servers before lists send `pr` alone). */
export interface ChangeEntry { title: string; pr: number | null; prs?: number[]; body: string }
/** A release an update brings, with its notes as entries. */
export interface UpdateRelease { version: string; publishedAt: string | null; url: string | null; entries: ChangeEntry[] }
/** relaunch: a release that replaces the whole app is in place; the app has to reopen. */
export type UpdateState = 'idle' | 'checking' | 'downloading' | 'verifying' | 'installing' | 'restarting' | 'relaunch' | 'error'
export interface UpdatesStatus {
  /** app: this copy replaces itself; clone and package: it is updated
   *  from outside (git, or a package manager); hosted: a Studio people
   *  share or the platform runs that cannot replace itself, as `reason` says. */
  mode: 'app' | 'clone' | 'hosted' | 'package'
  current: { version: string; builtAt: string | null }
  policy: UpdatePolicy
  latest: { version: string; publishedAt: string | null; notes: string | null; url: string | null } | null
  /** Every release newer than the running one, up to and including
   *  `latest`, newest first. */
  releases?: UpdateRelease[]
  available: boolean
  canInstall: boolean
  /** Why it cannot install, in plain words. */
  reason: string | null
  /** The commands that update a clone of the repository, or a packaged
   *  install's package manager command. */
  command?: string | null
  /** The sentence that introduces `command` for a packaged install; a clone
   *  has its own wording. */
  commandNote?: string | null
  /** Set for an install that a package manager owns. */
  package?: { kind: 'deb' | 'rpm' | 'other'; manager: 'apt' | 'dnf' | null; name: string } | null
  state: UpdateState
  progress: { bytes: number; total: number | null } | null
  error: string | null
  checkedAt: string | null
  /** The last check could not reach the release server; it checks again later. */
  offline?: boolean
  /** The version a rollback goes back to: the one the last update
   *  replaced, which Roll back downloads again (size: the download, null
   *  when the release is not known here). */
  previous: { version: string; size?: number | null } | null
  /** `error` is why Roll back failed. */
  rollbackFailed?: boolean
  /** The version the install under way goes to, whoever started it. */
  installing?: string
  /** On Windows the install waits before it replaces the app, for text not
   *  saved in the app's window (updateHold.ts). */
  heldForText?: boolean
  /** Install is set to auto and the update available is not installed by
   *  itself, since updates/rolled-back.json cannot be read: why, and what to do. */
  autoHeld?: string
  /** Install is set to auto and the update available is the version rolled
   *  back from (updates/rolled-back.json), which is not installed by itself. */
  rolledBackFrom?: string
  /** The last update changed the app's own window, which reopening runs. */
  reopen?: boolean
  /** A hosted deployment that updates itself (docs/DEPLOY.md): no window to reopen. */
  deployment?: boolean
  /** The person may not update this Studio: `reason` says who may, and only
   *  the version running is given. */
  adminsOnly?: boolean
  /** The signed releases on the channel, newest first (the running one included). */
  versions?: UpdateVersion[]
  /** On Stable while running a newer Preview: the newest Stable to go back to. */
  moveToStable?: { version: string } | null
  /** Preview was saved at the Studio's first start, from a Preview build,
   *  and the updates policy has not been saved since. */
  channelFromInstall?: boolean
  /** An update is ready and installs by itself once the Studio is idle:
   *  what it waited on at its last look, such as "a program running in an
   *  open terminal". */
  waitingFor?: string[]
  stateFormat?: number
  snapshots?: StateSnapshot[]
}

async function sendUpdates(url: string, method: 'POST' | 'PUT', body: unknown = {}): Promise<unknown> {
  const res = await fetch(url, { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error((data as { error?: string }).error ?? `${url}: ${res.status}`)
  return data
}

export const updatesApi = {
  /** Null where there are no updates: a server from before hosted Studios
   *  showed them answers 403, and one from before updates has no such route. */
  status: async (): Promise<UpdatesStatus | null> => {
    const res = await fetch('/api/updates')
    if (res.status === 403 || res.status === 404) return null
    const data = await res.json().catch(() => ({}))
    if (!res.ok) throw new Error((data as { error?: string }).error ?? `/api/updates: ${res.status}`)
    return 'mode' in data && 'current' in data ? data as UpdatesStatus : null
  },
  check: () => sendUpdates('/api/updates/check', 'POST') as Promise<UpdatesStatus>,
  install: () => sendUpdates('/api/updates/install', 'POST') as Promise<UpdatesStatus>,
  /** A version the person picked, older ones included; restoreState puts
   *  back the snapshot that version reads when it cannot read the state. */
  installVersion: (version: string, restoreState = false) =>
    sendUpdates('/api/updates/install', 'POST', { version, restoreState }) as Promise<UpdatesStatus>,
  inspect: (version: string) => sendUpdates('/api/updates/inspect', 'POST', { version }) as Promise<VersionCheck>,
  rollback: () => sendUpdates('/api/updates/rollback', 'POST') as Promise<UpdatesStatus>,
  /** The app window's page on Windows holds text not saved (renewed), or no
   *  longer does; no file name is sent. */
  holdForText: (on: boolean) => fetch('/api/updates/held', { method: on ? 'PUT' : 'DELETE' }).then(() => undefined),
  /** The open terminals, everyone's on this Studio, which a restart ends,
   *  how many are in use, and of those how many the Studio cannot see into
   *  (on another computer, piko, Windows); null for someone who may not
   *  update it, or a server from before. */
  terminals: async (): Promise<{ open: number; inUse: number; unseen: number } | null> => {
    try {
      const res = await fetch('/api/updates/terminals')
      if (!res.ok) return null
      const d = await res.json() as { open?: unknown; inUse?: unknown; unseen?: unknown }
      if (typeof d.open !== 'number' || typeof d.inUse !== 'number') return null
      return { open: d.open, inUse: d.inUse, unseen: typeof d.unseen === 'number' ? d.unseen : 0 }
    } catch { return null }
  },
  /** Saved with the other settings. */
  savePolicy: (updates: UpdatePolicy) => sendUpdates('/api/settings', 'PUT', { updates }).then(() => undefined),
}

const UPDATES_FOCUS = 'ade:updates-focus'
let updatesFocusPending = false

/** Opens Settings, General at its Updates tab. */
export function openUpdates(): void {
  updatesFocusPending = true
  location.hash = '#view=settings:updates'
  // Already on that page, the hash does not change; the section scrolls itself.
  window.dispatchEvent(new Event(UPDATES_FOCUS))
}

/** Calls `fn` when the Updates section is asked for, at once if it was asked
 *  for before the section was there to see it. */
export function onUpdatesFocus(fn: () => void): () => void {
  const run = () => { updatesFocusPending = false; fn() }
  if (updatesFocusPending) run()
  window.addEventListener(UPDATES_FOCUS, run)
  return () => window.removeEventListener(UPDATES_FOCUS, run)
}

// ---- the change log ----
/** A version of the change log with its entries. */
export interface ChangeVersion { version: string; date: string | null; entries: ChangeEntry[] }
export interface Changelog {
  /** False when this build carries no CHANGELOG.md. */
  included: boolean
  current: string
  /** Newest first. */
  versions: ChangeVersion[]
}
/** The change log; `after` keeps the versions newer than it. */
export const changelogApi = {
  get: async (after?: string): Promise<Changelog> => {
    const url = `/api/changelog${after ? `?after=${encodeURIComponent(after)}` : ''}`
    const res = await fetch(url)
    if (!res.ok) throw new Error(`/api/changelog: ${res.status}`)
    return res.json() as Promise<Changelog>
  },
}

/** Where What's new lives: a page of Help. */
export const WHATS_NEW_HASH = '#view=help:whats-new'
const WHATS_NEW = 'ade:whats-new'

/** Opens Help at What's new. */
export function openWhatsNew(): void {
  location.hash = WHATS_NEW_HASH
  // Already there, the hash does not change; Help switches pages itself.
  window.dispatchEvent(new Event(WHATS_NEW))
}

/** Calls `fn` when What's new is asked for. */
export function onWhatsNew(fn: () => void): () => void {
  window.addEventListener(WHATS_NEW, fn)
  return () => window.removeEventListener(WHATS_NEW, fn)
}

/** Where About lives: a page of Help. */
export const ABOUT_HASH = '#view=help:about'
const ABOUT = 'ade:about'

/** Opens Help at About. */
export function openAbout(): void {
  location.hash = ABOUT_HASH
  window.dispatchEvent(new Event(ABOUT))
}

/** Calls `fn` when About is asked for. */
export function onAbout(fn: () => void): () => void {
  window.addEventListener(ABOUT, fn)
  return () => window.removeEventListener(ABOUT, fn)
}

/** `reindexing`: the library keeps its own index (a person's library on a
 *  system), which the Studio updates after the change; the main library's
 *  index job is not for it. */
export interface UploadResult { saved: string[]; indexMs?: number; indexed?: boolean; indexError?: string; deferred?: boolean; reindexing?: boolean }
export interface Job {
  id: number
  kind: 'move' | 'delete' | 'index'
  phase: string
  state: 'running' | 'done' | 'error'
  done: number
  total: number
  current: string
  result: unknown
  error: string | null
  ms: number | null
}

export interface IndexJob {
  id: number
  kind?: 'build' | 'folder' | 'sweep' | 'delete' | 'move' | 'extdb'
  dir: string
  label?: string
  state: 'queued' | 'running' | 'done' | 'error' | 'cancelled'
  startedAt?: string
  runningAt?: string | null
  finishedAt?: string | null
  ms: number | null
  error: string | null
  threads?: number
  phases?: IndexPhase[]
  searchableAt?: string | null
  warnings?: string[]
  warningCount?: number
  /** Files no reader could read; `unread` names the first 50, with why. Absent from an older server. */
  unreadCount?: number
  unread?: UnreadFile[]
  /** Documents that were read but whose text is not in the index. */
  notIndexed?: number
  progress?: { phase: string; done: number; total: number; current: string | null; failed: string[] }
}

// ---- the model list ----
// Several places ask for it on the same mount: the chat package's picker,
// the availability banner, the credential notice, the fleet page. One
// in-flight request serves all of them, and a listing is reused for a
// short window so a remount does not refetch. The server keeps its own
// longer cache and refreshes in the background; this only stops the
// client asking three times for one answer.
export interface ModelsResponse {
  /** notAnswering: a model listed before whose list, or whose session's
   *  part of it, cannot be read now; kept, and a message to it still sent. */
  models: { id: string; name?: string; callable?: boolean; notAnswering?: boolean; [k: string]: unknown }[]
  impaired?: { id: string; locked: boolean; reason?: string; unlock_url: string | null }[]
  unreachableSessions?: unknown[]
  /** The gateway's or the endpoint's list could not be read (why): the
   *  models are not a list of what is offered. */
  partial?: string
  error?: string
  /** 'credential': nothing is listed since there is no account to list with. */
  kind?: string
  credential?: string
}
/** The mark the listing puts on the id and the name of a model whose
 *  provider refused the Studio's test request. The server takes it off a
 *  message's model; the model is the same one. */
const AVAILABILITY_MARK = / \[(locked|unavailable)\]$/
/** A model's id without its mark. */
export const unmarkedModelId = (id: string): string => id.replace(AVAILABILITY_MARK, '')
/** The mark on a model's id (" [unavailable]"), or ''. */
export const availabilityMark = (id: string): string => AVAILABILITY_MARK.exec(id)?.[0] ?? ''
const MODELS_REUSE_MS = 15_000
let modelsAt = 0
let modelsLast: ModelsResponse | null = null
let modelsInFlight: Promise<ModelsResponse> | null = null
export function fetchModels(opts: { refresh?: boolean } = {}): Promise<ModelsResponse> {
  if (!opts.refresh && modelsLast && Date.now() - modelsAt < MODELS_REUSE_MS) return Promise.resolve(modelsLast)
  if (modelsInFlight) return modelsInFlight
  modelsInFlight = fetch(opts.refresh ? '/api/chat/models?refresh=1' : '/api/chat/models')
    .then(async r => {
      if (!r.ok) throw new Error(`models: ${r.status}`)
      const d = (await r.json()) as ModelsResponse
      modelsLast = d; modelsAt = Date.now()
      return d
    })
    .finally(() => { modelsInFlight = null })
  return modelsInFlight
}
/** Forget the reused listing, so the next ask goes to the server. */
export function forgetModels(): void { modelsLast = null; modelsAt = 0 }

/** The machine a person's library is on, as the server names it (machine;
 *  reached or site from a server that does not say). */
export const userMachine = (u: Pick<UserLibrary, 'site' | 'machine' | 'reached'>): string => u.machine ?? u.reached ?? u.site

/** The host a person's library is on as it is shown: over ssh as it was
 *  added (shown), else userMachine. userMachine stays the key. */
export const userShown = (u: Pick<UserLibrary, 'site' | 'machine' | 'reached' | 'shown'>): string => u.shown || userMachine(u)

/** The machine of a person's library as its label is drawn: over ssh by its
 *  host as it was added, with the address ssh reaches in its title. */
export const userMachineRef = (u: Pick<UserLibrary, 'site' | 'machine' | 'reached' | 'shown' | 'transport'>): MachineRef => {
  if (u.transport !== 'ssh') return { name: u.site }
  const name = userShown(u)
  return u.reached && u.reached !== name ? { name, kind: 'ssh', hostname: u.reached } : { name, kind: 'ssh' }
}

/** GET /api/memory. */
export interface MemoryInfo {
  limit: { limit: number; of: string; source: 'default' | 'deployment' | 'app'; locked: boolean; total: number; error?: string }
  used: { studio: number; server: number; byClass?: Record<string, number>; computerLow: boolean; pressure: number; available: number; at: string }
  stops: { pid: number; name: string; class: string; rss: number; total: number; limit: number; computerLow: boolean; at: string }[]
  /** Whether the Studio measures and stops what it starts here (Linux). */
  governed: boolean
  /** Whether this person may change it: an administrator, and not locked. */
  canChange?: boolean
  /** The least limit the server takes. */
  floor?: number
}
