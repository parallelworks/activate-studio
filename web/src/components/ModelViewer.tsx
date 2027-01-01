import { useEffect, useRef, useState } from 'react'
import { Callout, Loader } from '@parallelworks/ui'
import * as THREE from 'three'
import { OrbitControls } from 'three/addons/controls/OrbitControls.js'
import { withLibrary } from '../api'
import { AUTO_REQUEST } from '../ownRequest'

interface ModelMesh {
  name?: string
  color?: [number, number, number]
  positions: Float32Array
  normals?: Float32Array
  indices?: Uint32Array
}

interface ModelPayload { format: string; meshes: ModelMesh[]; triangles: number }

interface Span { o: number; n: number }
interface HeaderMesh { name?: string; color?: [number, number, number]; positions: Span; normals?: Span; indices?: Span }

/**
 * Read the binary reply described in server/src/model.ts: a length-prefixed
 * JSON header followed by the arrays. The typed arrays are views onto the
 * response buffer rather than copies of it, so a large part costs its own
 * size once and nothing more.
 */
function decodeModel(buf: ArrayBuffer): ModelPayload {
  const headerLength = new DataView(buf).getUint32(0, true)
  const header = JSON.parse(new TextDecoder().decode(new Uint8Array(buf, 4, headerLength))) as
    { format: string; triangles: number; meshes: HeaderMesh[] }
  const base = 4 + headerLength
  return {
    format: header.format,
    triangles: header.triangles,
    meshes: header.meshes.map(m => ({
      name: m.name,
      color: m.color,
      positions: new Float32Array(buf, base + m.positions.o, m.positions.n),
      normals: m.normals ? new Float32Array(buf, base + m.normals.o, m.normals.n) : undefined,
      indices: m.indices ? new Uint32Array(buf, base + m.indices.o, m.indices.n) : undefined,
    })),
  }
}

/**
 * The route that serves a model. A chat reply's embed names its library,
 * the main one when its link names none, as the reply's images and pages
 * do, so its path is read there whichever library the tab has open. With
 * All libraries open, the tab would take the path's first folder for a
 * library. The Library's own viewer passes no library and its path as the
 * tab reads it.
 */
export function modelUrl(path: string, library?: string): string {
  const url = `/api/kb/model?path=${encodeURIComponent(path)}`
  return library ? `${url}&library=${encodeURIComponent(library)}` : withLibrary(url)
}

export function ModelViewer({ path, library }: { path: string; library?: string }) {
  const mountRef = useRef<HTMLDivElement | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [info, setInfo] = useState<string>('')

  useEffect(() => {
    const mount = mountRef.current
    if (!mount) return
    setLoading(true)
    setError('')
    let disposed = false
    let raf = 0
    const renderer = new THREE.WebGLRenderer({ antialias: true, alpha: true })
    renderer.setPixelRatio(window.devicePixelRatio)
    mount.appendChild(renderer.domElement)

    const scene = new THREE.Scene()
    const camera = new THREE.PerspectiveCamera(45, 1, 0.01, 10000)
    scene.add(new THREE.HemisphereLight(0xffffff, 0x64748b, 1.6))
    const key = new THREE.DirectionalLight(0xffffff, 1.4)
    key.position.set(1, 2, 1.5)
    scene.add(key)

    const controls = new OrbitControls(camera, renderer.domElement)
    controls.enableDamping = true

    const size = () => {
      const w = mount.clientWidth || 600
      const h = mount.clientHeight || 420
      renderer.setSize(w, h)
      camera.aspect = w / h
      camera.updateProjectionMatrix()
    }
    size()
    const ro = new ResizeObserver(size)
    ro.observe(mount)

    // Drawn after the file's own read (the person's try), and in a chat
    // reply's embed each time the chat is shown: the page's own read.
    fetch(modelUrl(path, library), { headers: AUTO_REQUEST })
      .then(async r => {
        if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error ?? `${r.status}`)
        return decodeModel(await r.arrayBuffer())
      })
      .then(payload => {
        if (disposed) return
        const group = new THREE.Group()
        for (const m of payload.meshes) {
          const geo = new THREE.BufferGeometry()
          geo.setAttribute('position', new THREE.BufferAttribute(m.positions, 3))
          if (m.normals?.length) geo.setAttribute('normal', new THREE.BufferAttribute(m.normals, 3))
          if (m.indices?.length) geo.setIndex(new THREE.BufferAttribute(m.indices, 1))
          if (!m.normals?.length) geo.computeVertexNormals()
          const color = m.color
            ? new THREE.Color(m.color[0], m.color[1], m.color[2])
            : new THREE.Color('#7fa3c0')
          const mat = new THREE.MeshStandardMaterial({ color, metalness: 0.15, roughness: 0.6 })
          group.add(new THREE.Mesh(geo, mat))
        }
        // Center the part and back the camera off along the box diagonal.
        const box = new THREE.Box3().setFromObject(group)
        const center = box.getCenter(new THREE.Vector3())
        const radius = box.getSize(new THREE.Vector3()).length() / 2 || 1
        group.position.sub(center)
        scene.add(group)

        const grid = new THREE.GridHelper(radius * 4, 20, 0x94a3b8, 0xcbd5e1)
        ;(grid.material as THREE.Material).transparent = true
        ;(grid.material as THREE.Material).opacity = 0.35
        grid.position.y = box.min.y - center.y
        scene.add(grid)

        camera.position.set(radius * 1.6, radius * 1.2, radius * 1.6)
        camera.near = radius / 100
        camera.far = radius * 40
        camera.updateProjectionMatrix()
        controls.update()

        setLoading(false)
        setInfo(`${payload.format.toUpperCase()}, ${payload.triangles.toLocaleString()} triangles, ${payload.meshes.length} ${payload.meshes.length === 1 ? 'body' : 'bodies'}. Drag to rotate, scroll to zoom, right-drag to pan.`)
      })
      .catch(e => { if (!disposed) { setLoading(false); setError(`Could not load model: ${String((e as Error).message ?? e)}`) } })

    const tick = () => {
      controls.update()
      renderer.render(scene, camera)
      raf = requestAnimationFrame(tick)
    }
    tick()

    return () => {
      disposed = true
      cancelAnimationFrame(raf)
      ro.disconnect()
      controls.dispose()
      renderer.dispose()
      scene.traverse(o => {
        const mesh = o as THREE.Mesh
        if (mesh.geometry) mesh.geometry.dispose()
        const mat = mesh.material as THREE.Material | THREE.Material[] | undefined
        if (Array.isArray(mat)) mat.forEach(m => m.dispose())
        else mat?.dispose()
      })
      mount.removeChild(renderer.domElement)
    }
  }, [path, library])

  return (
    <div className="model-viewer">
      <div ref={mountRef} className="model-canvas" />
      {loading && <div className="muted pad"><Loader inline size={16} label="Loading model…" /></div>}
      {error && <Callout tone="error" className="viewer-callout">{error}</Callout>}
      {info && <p className="model-info">{info}</p>}
    </div>
  )
}
