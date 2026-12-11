import { afterEach, describe, expect, it } from 'vitest'
import { setLibrary, settleLibraries } from '../src/api'
import { modelUrl } from '../src/components/ModelViewer'

describe('the 3D model route', () => {
  afterEach(() => setLibrary('kb'))

  it('reads a chat embed in its own library while All libraries is open', () => {
    settleLibraries(['kb', 'remote'])
    setLibrary('all')
    // Was /api/kb/model?path=assemblies%2Fpart.stp&library=models: "no library named models".
    expect(modelUrl('models/assemblies/part.stp', 'kb')).toBe('/api/kb/model?path=models%2Fassemblies%2Fpart.stp&library=kb')
    expect(modelUrl('a/part.stl', 'remote')).toBe('/api/kb/model?path=a%2Fpart.stl&library=remote')
  })

  it('reads the Library viewer path as the tab does', () => {
    settleLibraries(['kb', 'remote'])
    setLibrary('all')
    expect(modelUrl('remote/a/part.stl')).toBe('/api/kb/model?path=a%2Fpart.stl&library=remote')
    expect(modelUrl('kb/a/part.stl')).toBe('/api/kb/model?path=a%2Fpart.stl')
    setLibrary('remote')
    expect(modelUrl('a/part.stl')).toBe('/api/kb/model?path=a%2Fpart.stl&library=remote')
    setLibrary('kb')
    expect(modelUrl('a/part.stl')).toBe('/api/kb/model?path=a%2Fpart.stl')
  })
})
