/**
 * What piko may do without asking, in words a person reads under the message
 * box, for the package's permission picker. piko has five modes, and each
 * says what it does and no more:
 *
 * - read-only: piko refuses every tool that changes something, so it reads
 *   and asks nothing about edits;
 * - plan: it writes a plan and changes nothing until the plan is approved;
 * - accept-edits: it edits files, and asks before commands;
 * - auto: it edits files, and an automatic reviewer answers most of what a
 *   person would be asked, so it still asks now and then;
 * - bypass-permissions: it asks nothing.
 *
 * Each hint begins with piko's own name for the mode, which Settings, piko
 * in a terminal and piko's limit use.
 *
 * A piko session whose picker greys Plan out still plans through piko's plan
 * route, which /plan in the box takes (server-go chat, pwcodeproxy.go).
 */
export const PIKO_PERMISSION_WORDS = {
  // The picker's name, as the package has it; the note under a refused step
  // finds the picker by it (session/ModeRefusalNote.tsx).
  choose: 'Choose what the agent may do',
  readOnly: 'Reads only',
  readOnlyHint: 'Read only: the workspace can be read but not changed.',
  plan: 'Plans only',
  planHint: 'Plan: nothing is changed while a plan is drafted for you to approve.',
  acceptEdits: 'Edits files without asking',
  acceptEditsHint: 'Accept edits: files are changed without your review. Commands ask first.',
  auto: 'Rarely asks',
  autoHint: 'Auto: files are changed without asking, and an automatic reviewer answers most of what would ask you.',
  bypassPermissions: 'Works without asking',
  bypassPermissionsHint: 'Bypass permissions: nothing asks first, including commands that change the system.',
  // Only a machine held to Read only rules Plan out.
  planAboveCeiling: () => "Unavailable: this machine's settings allow piko to read only from here.",
  planUnsupported: 'Type /plan in the message box to plan.',
}
