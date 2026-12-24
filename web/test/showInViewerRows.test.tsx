import { describe, expect, it } from 'vitest'
import type { ToolCallPart } from '@parallelworks/ui/ai'
import { gufiToolPresentation } from '../src/components/GufiCommands'
import fixture from './fixtures/show-in-viewer-parts.json'

// Each part is what the server stores for a show_in_viewer call (the
// Studio's loop) or what piko has of it, written by the Go test
// TestShowInViewerStoredParts: the same part shows live and when the chat
// is opened again.
const parts = fixture.parts as { case: string; engine: string; shown: boolean; part: ToolCallPart }[]

describe("show_in_viewer's row, from the parts the server stores", () => {
  it('has every kind of file shown and every way one is not, in both forms', () => {
    expect(parts.filter(p => p.shown).length).toBeGreaterThanOrEqual(14)
    expect(parts.filter(p => !p.shown).length).toBeGreaterThanOrEqual(12)
    expect(new Set(parts.map(p => p.engine))).toEqual(new Set(['studio', 'piko']))
  })

  for (const p of parts) {
    it(`${p.engine}: ${p.case} reads ${p.shown ? 'Opened' : 'Looked for'}`, () => {
      const row = gufiToolPresentation(p.part)
      expect(row?.label).toMatch(p.shown ? /^Opened / : /^Looked for /)
      expect(row?.group?.(1)).toBe(p.shown ? 'Opened 1 file' : 'Looked for 1 file')
      // The words after the row are for the person, never the model's.
      expect(row?.summary).not.toMatch(/markdown|inline|your reply|Call show_in_viewer|Say that/)
    })
  }

  it('says what was shown in plain words', () => {
    const summary = (engine: string, c: string) => gufiToolPresentation(parts.find(p => p.engine === engine && p.case === c)!.part)?.summary
    expect(summary('studio', 'PDF page in another library')).toBe('page 1, from Papers')
    expect(summary('studio', 'PDF page in the main library')).toBe('page 1')
    expect(summary('studio', 'image in another library')).toBe('image, from Papers')
    expect(summary('studio', '3D model in another library')).toBe('3D model, from Papers')
    expect(summary('studio', 'workflow diagram')).toBe('diagram')
    expect(summary('piko', 'PDF page in another library')).toBe('page 1')
    expect(summary('piko', 'Office page in another library')).toBe('page 1')
    expect(summary('piko', 'image in another library')).toBe('image')
    expect(summary('piko', '3D model in another library')).toBe('3D model')
    expect(summary('piko', 'link only in another library')).toBe('link only')
    expect(summary('piko', 'workflow diagram')).toBe('diagram')
    expect(summary('piko', 'not found in the library named')).toBe('Not found in Papers')
  })
})
