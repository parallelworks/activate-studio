package foldergate

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// noRequestSites is every place in the server that reaches the shared
// library's folder with no request of its own to ask the gate with, or
// that marks a context open, and why that is right. A new one fails
// TestEveryPlaceThatReachesTheSharedLibraryWithoutARequestIsListed until
// it is given the request or added here with its reason.
// whyLinkNumbers: what the Studio itself reads to follow a link as the
// person.
const whyLinkNumbers = "the Studio's own look at an item's identity and the inode numbers on its way, for a link that opens only where the person's account names the path itself (kb followAsPerson)"

var noRequestSites = map[string]string{
	// Libraries of a folder on this computer that the person writes in.
	"folder kb/localfiles.go:localFiles.CreateText":      whyLocalWrite,
	"folder kb/localfiles.go:localFiles.Get":             whyLocalWrite,
	"folder kb/localfiles.go:localFiles.List":            whyLocalWrite,
	"folder kb/localfiles.go:localFiles.OpenText":        whyLocalWrite,
	"folder kb/localfiles.go:localFiles.SaveText":        whyLocalWrite,
	"folder kb/localfiles.go:localFiles.files":           whyLocalWrite,
	"folder kb/localfiles.go:localFiles.partsDir":        whyLocalWrite,
	"root kb/localfiles.go:localFiles.files":             whyLocalWrite,
	"root agentsmd/service.go:Service.Folder":            whyLocalWrite,
	"folder libapi/localwrite.go:Service.alsoHeld":       whyLocalWrite + "; re-indexes the main library's folders a write elsewhere touched, as its own sync would",
	"root libapi/localwrite.go:Service.alsoHeld":         whyLocalWrite,
	"folder libapi/localwrite.go:Service.mainFollowed":   whyLocalWrite + "; names the main folder to find the libraries inside or around it",
	"root libapi/localwrite.go:Service.mainFollowed":     whyLocalWrite,
	"nocontext libapi/localwrite.go:Service.localLanded": whyLocalWrite + "; reads the library's record after a transfer landed in it",
	"root libapi/localwrite.go:Service.localFollow":      whyLocalWrite,
	"root libapi/localwrite.go:Service.localRoots":       whyRecord,
	"root libapi/localwrite.go:Service.setWrite":         whyRecord,
	"root libapi/localwrite.go:Service.wireLocalWrite":   whyRecord,
	"folder kb/localfiles.go:localFiles.keep":            whyLocalWrite,
	"root kb/uploadparts.go:Module.startParts":           whyLooked + "; marks an upload as one into a library of a folder on this computer from the library its own request looked up (spaceOf), never the shared one",
	"root kb/uploadparts.go:partUpload.record":           whyLocalWrite + "; keeps that library's folder, and where the upload's parts are on disk, in the Studio's own record of the upload",
	"root kb/uploadparts.go:Module.localOf":              whyLocalWrite + "; finds the folder of the library a record from before names, at the start, and leaves the shared library out (Primary)",
	"root kb/uploadparts.go:Module.clearLocalLeft":       whyLocalWrite + "; removes the Studio's own unfinished upload in it at the start, as clearUploads does in the main library, and leaves the shared library out (Primary)",
	"folder libapi/localwrite.go:Service.localHolds":     "names the main folder only to refuse taking it away from a library of a folder on this computer; opens nothing",
	"root libapi/localwrite.go:Service.localHolds":       whyRecord,
	"folder libapi/localwrite.go:Service.overlaps":       "Add a library's check, as the rest of the check: names the main folder to say a folder is in it; opens nothing",
	"root libapi/localwrite.go:Service.overlaps":         whyRecord,
	"root libapi/localwrite.go:Service.withOverlap":      whyRecord + "; the card of a library of a folder on this computer says what Add a library said",
	"root libapi/build.go:Service.rebuild":               "looks whether a library's folder on this computer is still there, to refuse a build that would fail; opens nothing in it",
	"root libraries/localwrite.go:LocalWriteOffered":     whyRecord,
	"root libraries/localwrite.go:Registry.writeChoice":  whyRecord,
	"folder libraries/localwrite.go:Registry.HeldWhy":    whyHeld,
	"root libraries/localwrite.go:Registry.HeldWhy":      whyHeld,
	"folder libraries/localwrite.go:Registry.HeldWhyAt":  whyHeld + "; names the folder in it that is held",
	"root libraries/localwrite.go:Registry.HeldWhyAt":    whyHeld,
	"root kb/localfiles.go:held":                         whyHeld + "; the hook kb asks with, for the library its own request looked up",
	"folder libraries/localwrite.go:Registry.mainGone":   whyHeld + "; asks whether the main folder was indexed before (config.MainIndexedBefore)",
	"folder index/emptynow.go:Indexer.IndexedBefore":     "the Studio's own sync looks whether the main folder was indexed before, by its index and the mark of the folder it is of; opens nothing in the folder",
	"folder index/heldstart.go:Indexer.LookAtStart":      "the Studio's own look as it starts, before any request: stats the main folder and the folders recorded as mounts to find its holds again, and only keeps the index then",
	"folder index/heldstart.go:Indexer.heldAtStart":      "the Studio's own look as it starts, before any request: stats the main folder and the folders recorded as mounts to find its holds again, and only keeps the index then",
	"folder index/emptynow.go:Indexer.holdOnFollow":      "the index's job that follows a write, run by the Studio: lists the folder the write was in to see whether it is held, and only keeps the index then; what it writes is read only through routes the gate checks",
	// Marks.
	"open app/seed.go:App.SeedKnowledgeBase":    "the Studio laying out its own empty library at start",
	"open core/core.go:register":                "the Studio labeling its own personas at start",
	"open chat/foldergate.go:Module.folderMark": "the first line's own mark, after it let the call through",
	"open chat/foldergate.go:ToolCtx.gate":      "carries folderMark's open mark to a tool's search; unmarked stays unmarked",
	"open maps/maps.go:Module.rebuild":          "the map build the Studio runs for itself, read back only through libraryOf",
	"open server/server.go:Server.folderGate":   "the first line's own mark, after it let the request through",
	// Registry lookups with no request.
	"nocontext libraries/owned.go:Registry.AddOwned":    "checks a library being added, which is never the shared one",
	"nocontext libraries/registry.go:Registry.AddBuilt": "checks a library being added, which is never the shared one",
	"nocontext libraries/registry.go:Registry.Add":      "checks a library being added, which is never the shared one",
	// The shared library's root resolved with no request.
	"resolve chat/attachments.go:Module.attachmentRoutes": "the listing reads it only after mayAttach and Closed are asked of the request",
	"resolve chat/attachments.go:Module.refFor":           "called by the attachment routes after mayAttach, or for a file just written there",
	"resolve chat/kbedit.go:Module.libraryText":           "called only by place.text, which asks mainGate first",
	"resolve chat/kbfileops.go:prepareKBArgs":             "called by Prepare, which asks the gate first (gateCall)",
	"resolve chat/kbtools.go:Module.headText":             "asks mainGate of the label target's request first",
	"resolve chat/kbtools.go:Module.labelEntries":         "asks mainGate of the label target's request first",
	"resolve kb/list.go:Dirs":                             "called by the dirs route, which asks Require first",
	"resolve kb/ops.go:Files.abs":                         "every Files change asks reach(ctx) first",
	"resolve kb/routes.go:Module.deleteDir":               "a route: Changes on the shared library, refused by the first line, then DeleteDir asks reach(ctx)",
	"resolve kb/tags.go:Tags.Apply":                       "asks Require of its ctx first",
	"resolve kb/tags.go:Tags.upsertOne":                   "called by Apply, after its Require, and by the Studio's own passes over its index (ReapplyOverlay, CarryOver), which answer no request",
	// Places that name the shared library's folder or its index (folderNames).
	"folder agentsmd/folders_list.go:Service.Carriers":         "asks Require of the request first",
	"folder agentsmd/service.go:New":                           "start-up and configuration: names the folder, reads nothing for a request",
	"folder agentsmd/service.go:Service.Folder":                "asks Require of the request where the id may name the shared library (MayNameShared)",
	"folder app/app.go:New":                                    "start-up and configuration: names the folder, reads nothing for a request",
	"folder app/providers.go:App.primaryOnly":                  "whether the shared library's index exists, for the Studio's own state; no name or count",
	"folder app/reach.go:ownFiles":                             "marks the Studio's own files inside the folder, so they are never served; reads nothing",
	"folder app/seed.go:App.SeedKnowledgeBase":                 "the Studio laying out its own empty library at start",
	"folder chat/agentlib.go:Module.agentLibraryFiles":         "asks mainGate of the request first",
	"folder chat/agenttools.go:Module.toolStartAgent":          "start_agent is refused by the first line (piece 9); the folder is used only after mainLibraryWritable, which asks the gate",
	"folder chat/approvals.go:readFileContent":                 "called by attachmentContext, which leaves the shared library out while the setting is on, and by headText, which asks mainGate first",
	"folder chat/attachments.go:Module.attachmentBytes":        "ResolveShared asks the gate of the request first",
	"folder chat/attachments.go:Module.attachmentRoutes":       "every read asks ResolveShared or Closed of the request first",
	"folder chat/attachments.go:Module.kbRoot":                 "the accessor; its callers are listed",
	"folder chat/gonekept.go:Module.mayReadAttachment":         "ResolveShared asks the gate of the request first",
	"folder chat/attachments.go:Module.refFor":                 "called by the attachment routes after mayAttach, or for a file just written there",
	"folder chat/context.go:Module.promptSig":                  "a cache key for the prompt from the conventions file's and the index's stamps; never shown",
	"folder chat/context.go:Module.staticPrompt":               "reads the conventions file and the counts only while the setting is off",
	"folder chat/harnesschat.go:harnessTurn.finish":            "removes the empty folder harnessFolder made in the library, after mainLibraryWritable",
	"folder chat/harnesschat.go:harnessTurn.ownLinks":          "compares paths in the session's own answer with its folder; reads nothing",
	"folder chat/harnesschat.go:Module.harnessFolder":          "the harness route is refused by the first line (piece 4); its folder is made in the library only after mainLibraryWritable, which asks the gate",
	"folder chat/kbedit.go:Module.libraryText":                 "called only by place.text, which asks mainGate first",
	"folder chat/kbedit.go:Module.writeLibraryFile":            "called by place.write after ResolveShared, which asks the gate",
	"folder chat/kbedit.go:Module.writeNewLibraryFile":         "called by place.writeNew after ResolveShared, which asks the gate",
	"folder chat/computerpath.go:Module.localRoots":            whyPathOnComputer,
	"folder chat/kbfileops.go:Module.ensureFolder":             "ResolveShared asks the gate of the request first",
	"folder chat/kbfileops.go:prepareKBArgs":                   "called by Prepare, which asks the gate first (gateCall), and after mainLibraryWritable",
	"folder chat/kbtools.go:Module.headText":                   "asks mainGate of the label target's request first",
	"folder chat/kbtools.go:Module.labelEntries":               "asks mainGate of the label target's request first",
	"folder chat/module.go:New":                                "start-up and configuration: names the folder, reads nothing for a request",
	"folder chat/place.go:place.check":                         "ResolveShared asks the gate of the request first",
	"folder chat/place.go:place.folderAt":                      "ResolveShared asks the gate of the request first",
	"folder chat/place.go:place.removeEmpty":                   "ResolveShared asks the gate of the request first",
	"folder chat/place.go:place.images":                        "asks mainGate first",
	"folder chat/place.go:place.lockKey":                       "ResolveShared asks the gate of the request first",
	"folder chat/place.go:place.read":                          "ResolveShared asks the gate of the request first",
	"folder chat/place.go:place.write":                         "ResolveShared asks the gate of the request first",
	"folder chat/place.go:place.writeNew":                      "ResolveShared asks the gate of the request first",
	"folder chat/pwcodechat.go:Module.pwcodePromptFor":         "looks for the conventions file only while the setting is off",
	"folder chat/pwcodechat.go:Module.pwcodeTargetIn":          "the folder is a session's workspace on a Studio with no sign-in, after mainGate",
	"folder chat/pwcodeendpoint.go:Module.endpointTarget":      "the folder is a session's workspace on the endpoint daemon, which runs on a Studio with no sign-in only, after mainGate",
	"folder chat/pwcodepersona.go:Module.personaFolder":        "writes through agentsmd FolderToWrite, which asks the gate; on a Studio with no sign-in only",
	"folder chat/pwcodestart.go:Module.startFolder":            "names where a new chat would start on a Studio with no sign-in; reads nothing",
	"folder chat/readtools.go:Module.indexTextForTool":         "its library comes from namedLibrary, which asks the registry with the call's gate and refuses a closed call",
	"folder chat/readtools.go:Module.pagesCache":               "names the cache of a library from namedLibrary, which asks the registry with the call's gate and refuses a closed call",
	"folder chat/savechat.go:Module.saveChatHere":              "ResolveShared asks the gate of the request first",
	"folder chat/searchtools.go:Module.buildContext":           "called only by retrieve, which asks mainGate first; /v1 is refused by the first line (piece 8)",
	"folder chat/searchtools.go:Module.contextHits":            "called only by buildContext, after mainGate",
	"folder chat/searchtools.go:Module.searchKB":               "greps the folder only after reg.Scope, which refuses the shared library where the call may not reach it",
	"folder chat/studiofolder.go:Module.folderKind":            "compares a session's workspace with the folder; reads nothing",
	"folder chat/studiofolder.go:Module.studioSection":         "writes through agentsmd FolderToWrite, which asks the gate; on a Studio with no sign-in only",
	"folder chat/studiosession.go:Module.StudioSession":        "compares a session's workspace with the folder; reads nothing",
	"folder chat/viewertools.go:Module.toolShowInViewer":       "asks mainGate first; show_in_viewer is refused by the first line (piece 4)",
	"folder chat/workflowtools.go:Module.toolValidateWorkflow": "asks mainGate before it reads the path",
	"folder config/config.go:Config.GufiAvailable":             "start-up and configuration: names the folder, reads nothing for a request",
	"folder config/config.go:Load":                             "start-up and configuration: names the folder, reads nothing for a request",
	"folder core/core.go:register":                             "start-up and configuration: names the folder, reads nothing for a request",
	"folder core/model.go:Core.model":                          "reads the shared library only for a request built to read it as the person (ReadsAsPerson), else refuses",
	"folder core/setup.go:Core.setupIndex":                     "a setup route: Manages, the administrators' alone",
	"folder core/setup.go:Core.setupPrimaryFolder":             "a setup route: Manages, the administrators' alone",
	"folder core/setup.go:Core.setupStatus":                    "a setup route: Manages, the administrators' alone",
	"folder delegation/delegation.go:Service.files":            "called only by finish, which asks Require of its context first",
	"folder delegation/delegation.go:Service.Start":            "delegate is refused by the first line (piece 9); agentsmd FolderToWrite asks the gate before the folder is written",
	"folder extract/notepages.go:NotePages":                    "the look over the extraction cache after a build, run by the Studio over the whole library; what it counts is shown only through routes the gate checks",
	"folder extract/pass.go:Extractor.Run":                     "the extraction pass of the index's build, run by the Studio over the whole library",
	"folder extract/pass.go:Extractor.UnchangedOnline":         "the extraction pass of the index's build, run by the Studio over the whole library",
	"folder extract/pass.go:Extractor.walkAll":                 "the extraction pass of the index's build, run by the Studio over the whole library",
	"folder fleet/fleet.go:Fleet.newestMtime":                  "asks Require with no request, which refuses while the setting is on",
	"folder fleet/wake.go:Fleet.folder":                        "asks Require with no request, which refuses while the setting is on; wake refuses then too",
	"folder fleet/wake.go:Fleet.wake":                          "refused while the setting is on (refused), before the folder is used",
	"folder gettingstarted/routes.go:Module.FactsOf":           "whether the folder holds a file, looked at only while the setting is off",
	"folder index/access.go:Indexer.accessAnswer":              "the setting's own route, GET and POST /api/index/access: Manages, the administrators' alone",
	"folder index/access.go:Indexer.changeGroups":              "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/access.go:Indexer.checkAccess":               "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/access.go:Indexer.defaultTree":               "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/access.go:Indexer.forHere":                   "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/access.go:Indexer.mirrorAll":                 "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/access.go:Indexer.newMirror":                 "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/access.go:Indexer.offNow":                    "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/access.go:Indexer.otherPlainTrees":           "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/access.go:Indexer.place":                     "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/access.go:Indexer.plainTrees":                "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/access.go:Indexer.readInUse":                 "the read once a new tree is in use, at that start or with Check again: the administrator who turned it on, or the one asking, reads the index's top as themselves (SharedReadCheck), and what failed is a line on the card",
	"folder index/access.go:Indexer.registerAccess":            "the setting's own route, GET and POST /api/index/access: Manages, the administrators' alone",
	"folder index/access.go:Indexer.removeLeftover":            "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/access.go:Indexer.removeOther":               "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/access.go:Indexer.removeReplaced":            "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/access.go:Indexer.stagingDirs":               "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder config/indexaccess.go:ResolveIndex":                "the setting's record and the tree's mark, read and written by the Studio at start and when the setting changes; they name the library's main folder and hold none of its files",
	"folder config/indexseal.go:IndexRecord.ofLibrary":         "the setting's record and the tree's mark, read and written by the Studio at start and when the setting changes; they name the library's main folder and hold none of its files",
	"folder config/indexseal.go:WriteIndexRecord":              "the setting's record and the tree's mark, read and written by the Studio at start and when the setting changes; they name the library's main folder and hold none of its files",
	"folder index/access.go:Indexer.freeTree":                  "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/access.go:Indexer.startAccessAs":             "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/buildmark.go:Indexer.countTreeTables":        "the Studio's own look, once at a start, at whether an earlier version's first build of the index ended: three counts, used only to begin that build",
	"folder index/accessstart.go:Indexer.places":               "the setting's record and the tree's mark, read and written by the Studio at start and when the setting changes; they name the library's main folder and hold none of its files",
	"folder index/accessstart.go:Indexer.rebuildAtStart":       "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/accessstart.go:Indexer.recordOf":             "the setting's record and the tree's mark, read and written by the Studio at start and when the setting changes; they name the library's main folder and hold none of its files",
	"folder index/peoplegufi.go:Indexer.bringGufi":             "the GUFI people's own accounts run on the index: the copy of the GUFI programs beside the tree, made, checked and removed by the Studio; it holds no file of the library",
	"folder index/peoplegufi.go:Indexer.gufiLook":              "the GUFI people's own accounts run on the index: the copy of the GUFI programs beside the tree, made, checked and removed by the Studio; it holds no file of the library",
	"folder index/peoplegufi.go:Indexer.gufiInStep":            "the GUFI people's own accounts run on the index: the copy of the GUFI programs beside the tree, made, checked and removed by the Studio; it holds no file of the library",
	"folder index/peoplegufi.go:Indexer.removeGufiCopy":        "the GUFI people's own accounts run on the index: the copy of the GUFI programs beside the tree, made, checked and removed by the Studio; it holds no file of the library",
	"folder index/rollup.go:Indexer.beginLooking":              "the start of the process that holds the index lock: the index tree's top closed and its notes read or removed, by the Studio",
	"folder index/rollup.go:Indexer.othersIndex":               "the start of a process without the index lock: whether the setting is on, from what the start read; nothing of the library is read",
	"folder index/rollup.go:Indexer.loadRolls":                 "the notes of the index's databases the passes looked in, read and written by the Studio; they hold inodes and change times, no names",
	"folder index/rollup.go:Indexer.noteBuilt":                 "the notes of the index's databases the passes looked in, read and written by the Studio; they hold inodes and change times, no names",
	"folder index/rollup.go:Indexer.rollHead":                  "the notes of the index's databases the passes looked in, read and written by the Studio; they hold inodes and change times, no names",
	"folder index/saves.go:Indexer.notASave":                   "the Studio's own sync, which carries a label over a save: it does nothing while the library follows its folders' permissions (keepsSaves), and answers no request",
	"folder index/saves.go:Indexer.savedNow":                   "the Studio's own sync, which carries a label over a save: it does nothing while the library follows its folders' permissions (keepsSaves), and answers no request",
	"folder index/saves.go:Indexer.settleSaves":                "the Studio's own sync, which carries a label over a save: it does nothing while the library follows its folders' permissions (keepsSaves), and answers no request",
	"folder index/saves.go:Indexer.hadFiles":                   "the Studio's own sync, which carries a label over a save: it does nothing while the library follows its folders' permissions (keepsSaves), and answers no request",
	"folder index/saves.go:Indexer.ownLabels":                  "the Studio's own sync, which carries a label over a save: it does nothing while the library follows its folders' permissions (keepsSaves), and answers no request",
	"folder index/saves.go:jobCtx.compareSaves":                "the Studio's own sync, which carries a label over a save: it does nothing while the library follows its folders' permissions (keepsSaves), and answers no request",
	"folder index/saves.go:Indexer.labelsChanged":              "called only by Tags.Apply, after its Require, for the paths it labels; does nothing while the library follows its folders' permissions, and answers nothing",
	"folder index/saves.go:saves.notes":                        "the Studio's own sync, which carries a label over a save: it does nothing while the library follows its folders' permissions (keepsSaves), and answers no request",
	"folder kb/tags.go:Tags.CarryOver":                         "called only by the index's settleSaves, which does nothing while the library follows its folders' permissions",
	"resolve kb/tags.go:Tags.CarryOver":                        "called only by the index's settleSaves, which does nothing while the library follows its folders' permissions",
	"folder index/statewrite.go:Indexer.sealedWrite":           "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/statewrite.go:Indexer.treeBehind":            "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/statewrite.go:Indexer.treePutBack":           "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/statewrite.go:Indexer.writeSyncState":        "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder updates/routes.go:Register":                        "the updater's refusal of a version without the setting, which asks only whether it is on",
	"folder index/access.go:Indexer.treesOf":                   "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/history.go:History.Capture":                  "the index's history, taken by the build; its routes are refused by the first line while the setting is on",
	"folder index/history.go:History.indexMtime":               "the index's history, taken by the build; its routes are refused by the first line while the setting is on",
	"folder index/history.go:History.kbRel":                    "the index's history, taken by the build; its routes are refused by the first line while the setting is on",
	"folder index/indexer.go:Indexer.mine":                     "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/indexer.go:Indexer.recordRun":                "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/indexer.go:Indexer.Status":                   "the index's state; its route gives the folder only to administrators while the setting is on, everyone else whether it runs, is built and last synced",
	"folder index/indexer.go:New":                              "start-up and configuration: names the folder, reads nothing for a request",
	"folder index/indexer.go:PathsOf":                          "start-up and configuration: names the folder, reads nothing for a request",
	"folder index/library.go:Indexer.LibraryWork":              "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/links.go:Indexer.applyLinks":                 "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/links.go:Indexer.dropDrawn":                  "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/links.go:Indexer.outsideLinks":               "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/pipeline.go:Indexer.cleanRel":                "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/pipeline.go:Indexer.ReconcileFolder":         "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/pipeline.go:Indexer.reconcileProtected":      "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/pipeline.go:Indexer.StartDelete":             "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/pipeline.go:Indexer.stashed":                 "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/pipeline.go:jobCtx.buildAt":                  "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/pipeline.go:jobCtx.buildWholeFolder":         "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/pipeline.go:jobCtx.extractDocuments":         "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/pipeline.go:jobCtx.extractWithinLimit":       "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/pipeline.go:jobCtx.indexAlone":               "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/pipeline.go:jobCtx.indexSubtree":             "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/pipeline.go:jobCtx.names":                    "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/pipeline.go:jobCtx.placeAlone":               "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/pipeline.go:jobCtx.text":                     "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/routes.go:Indexer.register":                  "the index's routes: each that names or reads the folder asks Require or is Manages",
	"folder index/routes.go:Register":                          "the setup wizard's index state (Manages) and start-up",
	"folder index/sweep.go:Indexer.atStart":                    "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/sweep.go:Indexer.pendingDepthChange":         "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/sweep.go:Indexer.pruneCache":                 "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/sweep.go:Indexer.pruneCaches":                "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/sweep.go:Indexer.rebuildMap":                 "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/sweep.go:Indexer.scanKbDirsUntil":            "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/sweep.go:Indexer.settleNextSync":             "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/sweep.go:Indexer.sweepOnce":                  "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/sweep.go:jobCtx.applyDepthChange":            "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/words.go:notIndexed":                         "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/pageslook.go:Indexer.lookPages":              "the look over the extraction cache after the index's jobs, run by the Studio over the whole library; what it counts is shown only through routes the gate checks",
	"folder index/words.go:readWordTextPages":                  "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/words.go:WordsOptions.root":                  "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder index/words.go:WriteWords":                         "the index's build, sync and sweep, run by the Studio over the whole library; what they write is read only through routes the gate checks",
	"folder kb/hitlabels.go:Tags.folderMaps":                   "the labels kept for the shared library, read as the Studio for the label and search routes, which the first line refuses while the setting is on (piece 3)",
	"folder kb/hitlabels.go:Tags.indexDirs":                    "the labels kept for the shared library, read as the Studio for the label and search routes, which the first line refuses while the setting is on (piece 3)",
	"folder kb/kb.go:Roots.ExtractPath":                        "the accessor; its callers are listed",
	"folder kb/kb.go:RootsFrom":                                "start-up and configuration: names the folder, reads nothing for a request",
	"folder kb/libraries.go:Libraries.primary":                 "the shared library's record; what reads it asks the gate (registry, ResolveShared, Require)",
	"folder kb/ops.go:Files.abs":                               "every Files change asks reach(ctx) first",
	"folder kb/ops.go:Files.change":                            "every Files change asks reach(ctx) first",
	"folder kb/ops.go:Files.deleteDir":                         "asks reach(ctx) first",
	"folder kb/ops.go:Files.linkOr":                            "every Files change asks reach(ctx) first",
	"folder kb/ops.go:Files.keeper":                            "every Files change, and the Delete folder route, asks reach(ctx) before it",
	"folder kb/ops.go:Files.extractCache":                      "called by moveCaches, which Move calls after reach(ctx)",
	"folder kb/labellimit.go:Tags.FilesCarry":                  "the labels of files the chat's text search found with no GUFI here, which its gate let it make (foldergate closes a call to the shared library first)",
	"folder kb/overlay.go:Overlay.Adopt":                       "the labels' store, keyed by path; called by Tags, whose routes ask Require or are refused by the first line (piece 3)",
	"folder kb/overlay.go:Overlay.atPaths":                     "the labels' store, keyed by path; called by Tags, whose routes ask Require or are refused by the first line (piece 3)",
	"folder kb/overlay.go:Overlay.Get":                         "the labels' store, keyed by path; called by Tags, whose routes ask Require or are refused by the first line (piece 3)",
	"folder kb/overlay.go:Overlay.GetAbs":                      "the labels' store, keyed by path: only the path's own name is made from the folder; its callers ask Require or are refused by the first line (piece 3)",
	"folder kb/overlay.go:Overlay.migrate":                     "the labels' store moved at start; reads nothing for a request",
	"folder kb/overlay.go:Overlay.pruneLocked":                 "the labels' store kept to the files there, by the sweep",
	"folder kb/overlay.go:Overlay.reapply":                     "the labels' store written back after an index build",
	"folder kb/overlay.go:Overlay.Set":                         "the labels' store, keyed by path; called by Tags.Apply after its Require",
	"folder kb/routes.go:Module.cacheRoot":                     "the accessor; its callers in the file routes ask Require or read as the person",
	"folder kb/routes.go:Module.deleteDir":                     "a route: Changes on the shared library, refused by the first line, then DeleteDir asks reach(ctx)",
	"folder kb/routes.go:Module.dirs":                          "asks Require first",
	"folder kb/stats.go:Module.CorpusStats":                    "counts for the prompt (staticPrompt, only while the setting is off) and the setup wizard (Manages)",
	"folder kb/tags.go:Tags.Apply":                             "asks Require of its ctx first",
	"folder kb/tags.go:Tags.relOf":                             "a path within the index; reads nothing",
	"folder kb/tags.go:Tags.rowsRead":                          "the labels kept for the shared library, read as the Studio for the label and search routes, which the first line refuses while the setting is on (piece 3)",
	"folder kb/tags.go:Tags.upsertOne":                         "called by Apply, after its Require, and by the Studio's own passes over its index (ReapplyOverlay, CarryOver), which answer no request",
	"folder kb/upload.go:Files.TargetDir":                      "asks reach(ctx) first",
	"folder kb/upload.go:Files.fileOnTheWay":                   "called by TargetDir after reach(ctx)",
	"folder kb/upload.go:Files.upload":                         "called after TargetDir, which asks reach(ctx)",
	"folder kb/uploadparts.go:Module.clearUploads":             "removes the Studio's own unfinished uploads by the sweep",
	"folder kb/copywhole.go:Module.clearCopies":                "removes the Studio's own copies a stop cut off, at the start, as clearUploads does",
	"folder kb/copywhole.go:Files.copyWhole":                   "every Files change asks reach(ctx) first: Copy, before copyOne calls it; the copy is made with the Studio's account, as before, under a name beside its own in the same folder, so it has the mode and inherits the ACL and group the copy has, and becomes it by a link or rename of the same file",
	"folder kb/uploadparts.go:Module.startMainParts":           "an upload route: Changes, refused by the first line for anyone who may not change the shared library; then TargetDir asks reach(ctx)",
	"folder libapi/asperson.go:Service.sharedReadCheck":        "the reading as the person, on its system with their own key",
	"folder libapi/asperson.go:Service.sharedReading":          "where the shared library is read as the person; handed only to the reading itself",
	"folder libapi/asperson.go:Service.unplaced":               "whether the folder or its index is where a person's reading needs it; no name or count",
	"folder libapi/build.go:Service.checkLocalBuild":           "refuses a new library over the shared library's folder; reads nothing",
	"folder libapi/suggest.go:Service.takenPaths":              "keeps the shared library's folder out of suggested folders; reads nothing",
	"folder libraries/of.go:Of":                                "start-up and configuration: names the folder, reads nothing for a request",
	"folder libraries/registry.go:Registry.primaryIndexed":     "the registry's own record of the shared library; Get, Find and Scope refuse it where the request may not reach it",
	"folder libraries/registry.go:Registry.primaryLibrary":     "the registry's own record of the shared library; Get, Find and Scope refuse it where the request may not reach it",
	"folder maps/maps.go:Module.libraryOf":                     "asks Require where the id may name the shared library (MayNameShared)",
	"folder maps/maps.go:Of":                                   "start-up and configuration: names the folder, reads nothing for a request",
	"folder platform/fromapp.go:FromApp":                       "start-up and configuration: names the folder, reads nothing for a request",
	"folder platform/platform.go:New":                          "start-up and configuration: names the folder, reads nothing for a request",
	"folder platform/platform.go:Platform.KBRoot":              "the accessor; its callers are listed",
	"folder pwcode/terminal.go:Service.Terminal":               "the folder piko's list opens in when no chat is named, for the piko subcommand, which runs only on a Studio with no sign-in and as the account that owns its data (pikoWhose); reads nothing",
	"folder search/details.go:Engine.treeStatsNow":             "an empty root means the shared library's; its callers pass a library's own root, from the registry or the reading as the person",
	"folder search/engine.go:Engine.QueryAggregate":            "an empty root means the shared library's; its callers pass a library's own root, from the registry or the reading as the person",
	"folder search/engine.go:Engine.QueryPerDir":               "an empty root means the shared library's; its callers pass a library's own root, from the registry or the reading as the person",
	"folder search/held.go:Engine.shownRows":                   "compares a row's root with the index's; reads nothing",
	"folder search/held.go:Engine.showsText":                   "keeps text out of what the Studio may not read itself; reads no text",
	"folder search/of.go:Of":                                   "start-up and configuration: names the folder, reads nothing for a request",
	"folder search/query.go:Engine.plannerLabels":              "compares a library's root with the index's and takes the labels read for the request's person (Tags); reads nothing itself",
	"folder search/query.go:Engine.textWaits":                  "compares a library's root with the index's; reads nothing",
	"folder search/topology.go:Engine.Topology":                "an empty library means the shared library's; its route reads it as the person (piece 2) or is refused",
	"folder search/walk.go:Engine.searchVectorIn":              "an empty root means the shared library's; its callers pass a library's own root (scope) or are buildContext's, after mainGate",
	"folder search/walk.go:Engine.vectorsAvailable":            "whether the shared library's index exists; no name or count",
	"folder transfers/of.go:kbIndex.Removed":                   "drops from the index what a transfer the person was let through removed",
	"folder workflows/dag.go:Routes.kbDag":                     "asks Require, or reads as the person, first",
	// A folder reached through a library record (SourceRoot) or the shared
	// library's record looked up with no request (Libs.Get with its id).
	// Links read as the person (kb followAsPerson): the Studio's own look
	// at the folders on the way, whose inode numbers alone go to the
	// person's account, and which opens nothing unless that account names
	// the same path itself.
	"record kb/links.go:Module.followAsPerson":            whyLinkNumbers,
	"root kb/links.go:Module.followAsPerson":              whyLinkNumbers,
	"record kb/links.go:Module.makeLink":                  whyLinkNumbers,
	"root kb/links.go:Module.makeLink":                    whyLinkNumbers,
	"root userlibs/linknames.go:spaceFiles.NamesAsPerson": "the person's own reading, on their system with their key; told the top folder and numbers only",
	"record agentsmd/folders_list.go:Service.Carriers":    whyGated,
	"record agentsmd/service.go:Service.Folder":           whyGated,
	"record chat/kbfileops.go:mainLibraryAddable":         whyGated,
	"record chat/kbfileops.go:mainLibraryWritable":        whyGated,
	"record fleet/wake.go:Fleet.folder":                   whyGated,
	"root libapi/citedpaths.go:Service.citing":            whyGated,
	"root chat/computerpath.go:Module.localRoots":         whyPathOnComputer,
	"root chat/computerpath.go:Module.atLibraryTop":       whyTopOther,
	"root chat/computerpath.go:placeTopHas":               whyTopOther,
	"root chat/kbtools.go:Module.labelCandidates":         whyLooked,
	"root chat/readtools.go:Module.indexTextForTool":      whyLooked,
	"root chat/readtools.go:noFilesHere":                  whyLooked,
	"root chat/labeltools.go:personSaid.namesAs":          "compares the library's folder with what the person wrote, for a path written from the top of the computer; the library is the one its caller looked up for the request, and nothing is opened",
	"root chat/labelchange.go:Module.limitOf":             "takes over the folder of a library that is written through (place.space), which the shared library is not; opens nothing",
	"root chat/labelchange.go:labelLook.at":               whyLooked,
	"root chat/labelchange.go:labelLook.bringsIn":         whyLooked,
	"root chat/labelchange.go:labelLook.here":             "says only whether the library looked up for the request is on this computer",
	"root chat/labelchange.go:labelLook.in":               whyLooked,
	"root chat/searchtools.go:Module.toolListKBDir":       whyLooked,
	"root chat/searchtools.go:Module.folderEntries":       whyLooked,
	"root kb/folderat.go:Module.FolderFor":                whyLooked,
	"root kb/libraryroots.go:Module.libraryRootsOf":       whyLooked,
	"root kb/links.go:Module.look":                        whyLooked,
	"root kb/routes.go:Module.applyLibraryLabels":         whyLooked,
	"root kb/routes.go:Module.download":                   whyLooked,
	"root kb/routes.go:Module.file":                       whyLooked,
	"root kb/routes.go:Module.source":                     whyLooked,
	"root kb/routes.go:Module.treeBody":                   whyLooked,
	"root kb/selectionzip.go:Module.downloadItems":        whyLooked,
	"root kb/stat.go:Module.stat":                         whyLooked,
	"root kb/textedit.go:Module.openText":                 whyLooked,
	"root kb/textedit.go:Module.saveText":                 whyLooked,
	"root kb/textedit.go:Module.textTarget":               whyLooked,
	"root libapi/kbresolve.go:kbResolver.Stat":            whyLooked,
	"root libapi/originals.go:Service.OpenOriginal":       whyLooked,
	"root libapi/originals.go:Service.ownRootOf":          whyLooked,
	"root libapi/originals.go:Service.readOwnRemote":      whyLooked,
	"root search/details.go:Engine.Describe":              whyLooked,
	"root search/fileplace.go:Engine.FilePlace":           "names where a hit's file is, from the record of a library search_kb looked up for the request; gives nothing for the shared library, a library read as the person or a bucket, and opens nothing",
	"root search/remotefiles.go:Engine.FilesAs":           whyLooked,
	"root search/remotefiles.go:Engine.RemoteDownload":    whyLooked,
	"root search/remotefiles.go:Engine.RemoteFile":        whyLooked,
	"root search/nested.go:Engine.libFolders":             "compares the folders of the libraries a search or query looked up for the request (Registry.Scope, which asks Require for the shared library), to give a file two of them found once, under the closer one and only where that one found it too; follows the links in a folder's own path (EvalSymlinks) and opens nothing in it",
	"root transfers/of.go:libraryLocs":                    whyLooked,
	"root transfers/of.go:userFS":                         whyLooked,
	"root kb/resolve.go:Module.sharedFor":                 whyAsPerson,
	"root kb/which.go:SharedHas":                          whyAsPerson,
	"root kb/which.go:Module.libraryHas":                  whyLooked,
	"root chat/viewerfind.go:Module.libraryHas":           "show_in_viewer's check of one library: viewerHas sends the shared library to the person's reading (kb.SharedHas) while the setting applies, so this reaches its folder only with the setting off",
	"root libapi/asperson.go:Service.asPersonLib":         whyAsPerson,
	"root libraries/users.go:Users.sharedTarget":          whyAsPerson,
	"root userlibs/links.go:Module.lookAsPerson":          whyAsPerson,
	"root kb/libraries.go:fromDef":                        whyRecord,
	"root libapi/kbresolve.go:ToKB":                       whyRecord,
	"root libraries/registry.go:Registry.Add":             whyRecord,
	"root libraries/registry.go:Registry.AddBuilt":        whyRecord,
	"root libraries/registry.go:Registry.fromDef":         whyRecord,
	"root libraries/registry.go:Registry.userLibrariesOf": whyOwn,
	"root libapi/libapi.go:Register":                      "gives the page the folder of one of two libraries of one name (GET /api/config), only on a Studio nobody signs in to, where the shared library follows no folder's permissions; opens nothing in it",
	"root libraries/registry.go:Registry.SettingsView":    whyRecord,
	"root libraries/types.go:Public":                      whyRecord,
	"root libraries/users.go:UserDef.Mine":                whyRecord,
	"root libraries/users.go:UserDef.ShownLabel":          whyRecord,
	"root libraries/users.go:Users.Target":                whyRecord,
	"root libapi/suggest.go:Service.takenPaths":           whyRecord,
	"root libraries/omissions.go:FailureReason":           whyRecord,
	"root search/details.go:folderOf":                     whyRecord,
	"record chat/savechat.go:Module.mainLabel":            whyRecord,
	"root libconfig/check.go:earlier":                     whyConfig,
	"root libconfig/check.go:present":                     whyConfig,
	"root libconfig/check.go:remoteMain":                  whyConfig,
	"root libconfig/check.go:Where":                       whyConfig,
	"root libconfig/format.go:Export":                     whyConfig,
	"root libconfig/format.go:Normalize":                  whyConfig,
	"root libconfig/format.go:userEntry":                  whyConfig,
	"root libapi/build.go:builds.applyDepthChange":        whyBuild,
	"root libapi/build.go:builds.enrich":                  whyBuild,
	"root libapi/pageslook.go:builds.lookPages":           whyBuild,
	"root libapi/build.go:builds.fullBuild":               whyBuild,
	"root libapi/build.go:builds.indexAlone":              whyBuild,
	"folder index/readrest.go:jobCtx.readRest":            whyRest,
	"root kb/pagesread.go:Module.pagesRead":               whyLooked + "; opens the file only as the file view opens it (reach.Open), to say nothing of one that is not there, and takes no library whose folder it has not (SourceRoot)",
	"root libapi/pagesread.go:builds.indexFolderAlone":    whyRest,
	"root libapi/pagesread.go:pagesReader.place":          whyRest,
	"root libapi/build.go:builds.indexSubtree":            whyBuild,
	"root libapi/build.go:builds.paths":                   whyBuild,
	"root libapi/build.go:builds.syncIn":                  whyBuild,
	"root libapi/build.go:Service.buildAdd":               whyBuild,
	"root libapi/build.go:Service.buildCheck":             whyBuild,
	"root libapi/build.go:sourceOf":                       whyBuild,
	"root libapi/copy.go:builds.pull":                     whyBuild,
	"root libapi/extdbpreview.go:builds.extLibraries":     whyBuild,
	"root libapi/support.go:Service.supportText":          whyBuild,
	"root libapi/write.go:Service.addLibrary":             whyBuild,
	"root userlibs/build.go:Module.addBuildFor":           whyOwn,
	"root userlibs/build.go:Module.finishBuild":           whyOwn,
	"root userlibs/build.go:Module.probeFoldersInto":      whyOwn,
	"root userlibs/build.go:Module.rebuildAt":             whyOwn,
	"root userlibs/build.go:Module.startRemote":           whyOwn,
	"root userlibs/extdb.go:Module.startConvert":          whyOwn,
	"root userlibs/moveindex.go:Module.afterMove":         whyOwn,
	"root userlibs/moveindex.go:Module.moveLibrary":       whyOwn,
	"root userlibs/moveindex.go:Module.placeOfLost":       whyOwn,
	"root userlibs/moveindex.go:moving":                   whyOwn,
	"root userlibs/probe.go:Module.probeIndex":            whyOwn,
	"root userlibs/probe.go:Module.probeIndexNow":         whyOwn,
	"root userlibs/probe.go:Module.probePw":               whyOwn,
	"root userlibs/probe.go:Module.probeQueryOnly":        whyOwn,
	"root userlibs/probe.go:Module.probeSSH":              whyOwn,
	"root userlibs/probe.go:probe.buildJSON":              whyOwn,
	"root userlibs/shares.go:Module.dropAdopted":          whyOwn,
	"root userlibs/shares.go:spaceRoot":                   whyOwn,
	"root userlibs/spaces.go:Module.addSpace":             whyOwn,
	"root userlibs/userlibs.go:fromProbe":                 whyOwn,
	"root userlibs/userlibs.go:Module.public":             whyOwn,
	"root userlibs/userlibs.go:Module.recheckNow":         whyOwn,
	"root userlibs/userlibs.go:Module.setSSHOptions":      whyOwn,
	"root userlibs/workflow.go:Module.checkRun":           whyOwn,
	"record agentsmd/service.go:Service.FolderToWrite":    "Folder, called first, asks Require; the record is read only to compare its id",
	"record chat/savechat.go:Module.chatPlaces":           "offers the shared library as a place by label; the write is saveChatHere's, through ResolveShared, on a route the gate decides (POST .../save)",
	"root kb/liblabels.go:LibraryLabels.Prune":            "prunes labels of the other libraries (kb others, GET /api/tags), never the shared library's",
	"root libraries/omissions.go:Registry.Gap":            "asks only whether the Studio's account may open the folder's top, for a library its caller looked up with the gate asked; names and reads no file",
}

// Reasons shared by the places a library record's folder is reached.
const (
	whyGated = "asks Require (the gate of its request) before it uses the folder"
	// whyPathOnComputer: a library tool's path on the computer, compared
	// with the folders of the person's libraries to name it in its library
	// (chat/computerpath.go).
	whyPathOnComputer = "compares a path a tool call gave with the configured folders of the person's libraries (the main library's, and the others found on a request closed to the shared library), to name it as a path in its library before the gate decides on the call; follows the links in a folder's own path (EvalSymlinks) and opens nothing in it"
	whyTopOther       = "looks whether a path a tool call gave is there, folder by folder from the top, in a library other than the shared one (the shared library is looked at through place.folderAt and place.exists, which ask the gate of the marked request); stats each folder and lists nothing"
	whyLooked         = "acts on a library its caller looked up for the request (kb libByID or allLibs, Registry.Get, Find or Scope, namedLibrary, transfers resolve), each of which asks Require for the shared library; the person's reading of it has no SourceRoot"
	whyAsPerson       = "the shared library read as the person: its folder is on their system, reached with their own key"
	whyRecord         = "copies, compares or shows the path in a library's record; opens nothing in the folder"
	whyConfig         = "reads or writes the library settings (start, import check, export of the list); opens nothing in a folder"
	whyBuild          = "builds, probes or copies a library's index as the Studio, for an administrator (Manages routes) or on the Studio's own schedule; no person's reading"
	whyRest           = "reads the remaining pages of a scanned document and indexes its folder as the Studio, as a build does, for an ask taken by the gated route (kb pagesRead: Require, the file opened as the file view opens it, and the right to have the library indexed); what it writes is read only through routes the gate checks"
	// whyLocalWrite: a library of a folder on this computer that the person
	// writes in (kb.LocalFiles), only on a Studio nobody signs in to, where
	// the shared library follows no folder's permissions.
	whyLocalWrite = "a library of a folder on this computer written by the one person of a Studio nobody signs in to (kb.LocalFiles, kb.LocalAllowed); never the shared library, which follows no permissions there"
	whyOwn        = "a person's own library (internal/userlibs), never the shared one"
	// whyHeld: the one check that refuses writes in a library whose folder
	// is not there, or is empty and not the folder indexed.
	whyHeld = "looks whether a library's folder is still there and reads what its last sync recorded, to refuse a write in it while it is held; opens nothing in it"
)

// noRequestMethods take a context first and reach the shared library with
// it: called with context.Background() or TODO(), they reach it with none.
var noRequestMethods = []string{"Move", "Rename", "Copy", "DeletePaths", "DeleteDir", "DeleteFile", "TargetDir", "FetchURL",
	"ResolveShared", "Get", "Find", "Scope", "Overview", "Cluster", "Refresh", "Neighbors", "Apply", "ApplyLabels", "ApplyLabelsIn", "ApplyLabelsInLibrary"}

// folderNames name the shared library's folder and its index: a function
// that uses one reaches them by path, past the registry and the files
// routes, and is listed in noRequestSites with why it may.
var folderNames = map[string]bool{"KBRoot": true, "GufiIndex": true, "kbRoot": true, "ExtractCache": true}

// sharedIDs are how a call names the shared library: kb.Libraries.Get with
// one of them is its record, with no request asked ("record").
var sharedIDs = map[string]bool{`""`: true, `"kb"`: true, "PrimaryID": true, "kb.PrimaryID": true, "libraries.PrimaryID": true, "foldergate.SharedID": true}

func TestEveryPlaceThatReachesTheSharedLibraryWithoutARequestIsListed(t *testing.T) {
	root := ".."
	fs := token.NewFileSet()
	src := func(n ast.Node) string {
		var b bytes.Buffer
		printer.Fprint(&b, fs, n)
		return b.String()
	}
	found := map[string]int{}
	filepath.Walk(root, func(p string, st os.FileInfo, err error) error {
		if err != nil || st.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || strings.Contains(p, "testdata") {
			return nil
		}
		f, err := parser.ParseFile(fs, p, nil, 0)
		if err != nil {
			t.Errorf("%s: %v", p, err)
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		pkg := f.Name.Name
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			fn := fd.Name.Name
			if fd.Recv != nil && len(fd.Recv.List) > 0 {
				fn = strings.TrimPrefix(src(fd.Recv.List[0].Type), "*") + "." + fn
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok && folderNames[sel.Sel.Name] {
					found["folder "+rel+":"+fn]++
					return true
				}
				if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "SourceRoot" {
					found["root "+rel+":"+fn]++
					return true
				}
				c, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				callee := src(c.Fun)
				var args []string
				for _, a := range c.Args {
					args = append(args, src(a))
				}
				all := strings.Join(args, ", ")
				kind := ""
				switch {
				case (callee == "kb.Resolve" || callee == "Resolve" && pkg == "kb") && (strings.Contains(all, "KBRoot") || strings.Contains(all, "kbRoot")):
					kind = "resolve"
				case callee == "foldergate.Open" || callee == "Open" && pkg == "foldergate":
					kind = "open"
				case (strings.HasSuffix(callee, "Libs.Get") || strings.HasSuffix(callee, "Libraries.Get")) && len(args) > 0 && sharedIDs[args[0]]:
					kind = "record"
				case len(args) > 0 && (args[0] == "context.Background()" || args[0] == "context.TODO()"):
					for _, m := range noRequestMethods {
						if strings.HasSuffix(callee, "."+m) {
							kind = "nocontext"
						}
					}
				}
				if kind != "" {
					found[kind+" "+rel+":"+fn]++
				}
				return true
			})
		}
		return nil
	})
	var keys []string
	for k := range found {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if _, ok := noRequestSites[k]; !ok {
			t.Errorf("%s reaches the shared library with no request: give it the request, or list it in noRequestSites with the reason", k)
		}
	}
	for k := range noRequestSites {
		if found[k] == 0 {
			t.Errorf("%s is listed but no longer there: take it out of noRequestSites", k)
		}
	}
	if len(found) < 150 {
		t.Errorf("the scan found only %d places; is it reading the server's code?", len(found))
	}
}
