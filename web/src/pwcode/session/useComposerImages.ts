import {
  fitImageWith,
  IMAGE_TYPES,
  type PwCodeImageType,
  type PwCodeSavedImage,
  useComposerImages as usePwCodeComposerImages,
} from '@parallelworks/piko'
import type { ComposerFiles } from '@parallelworks/ui/ai'
import { useCallback, useEffect, useMemo, useRef } from 'react'
import { pwCode } from '../api'
import { describeError } from '../describeError'

export {
  IMAGE_READ_MAX_BYTES as MAX_PASTE_BYTES,
  nextImageSeq,
  type PwCodeComposerImage as ComposerImage,
  type PwCodeSavedImage as SavedImage,
  type PwCodeTakenImages as TakenImages,
} from '@parallelworks/piko'

/** Scales an image down until it fits the terminal's paste limits, as clipimage.Fit does. */
export async function fitImage(file: Blob, mime: PwCodeImageType): Promise<{ blob: Blob; mime: PwCodeImageType }> {
  const bitmap = await createImageBitmap(file)
  try {
    const fitted = await fitImageWith(
      { width: bitmap.width, height: bitmap.height, size: file.size, type: mime },
      ({ width, height, type }) => {
        const canvas = new OffscreenCanvas(width, height)
        canvas.getContext('2d')?.drawImage(bitmap, 0, 0, width, height)
        return canvas.convertToBlob({ type })
      },
    )
    return fitted ? { blob: fitted.image, mime: fitted.mime } : { blob: file, mime }
  } finally {
    bitmap.close()
  }
}

function readBase64(file: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result).split(',')[1] ?? '')
    reader.onerror = () => reject(reader.error)
    reader.readAsDataURL(file)
  })
}

async function encode(file: File, mime: PwCodeImageType) {
  const fitted = await fitImage(file, mime)
  return { data: await readBase64(fitted.blob), mime: fitted.mime }
}

const preview = (file: File) => URL.createObjectURL(file)
const release = (url: string) => URL.revokeObjectURL(url)
const accept = IMAGE_TYPES.join(',')

/** Images waiting in composers now closed, by what each composer is for. */
export type KeptImages = Map<string, Promise<PwCodeSavedImage[]>>
type Keep = { in: KeptImages; as: string; when?: () => boolean }

/** Images for the next message, saved with the session (POST .../images) as
 *  they arrive, or kept here until there is a session to save them with
 *  (`saveTo`). `files` is the composer's: what its + picks, is dropped on the
 *  conversation or is pasted into it, held to the image types pw code takes. */
export function useComposerImages({
  api = pwCode,
  machine,
  sessionId,
  messages,
  after,
  numbering,
  keep,
  onError,
}: {
  api?: Pick<typeof pwCode, 'saveImage' | 'stageImage'>
  machine?: string
  sessionId?: string
  /** The live transcript: the fetched history misses what the terminal sent since. */
  messages: readonly { content?: string | null | undefined }[] | undefined
  /** The highest image number the messages before those hold (a long
   *  session is read from its end). */
  after?: number
  /** The counter every composer on one session numbers its images from. */
  numbering?: { current: number }
  /** Where the images waiting here go while this composer is closed, and come
   *  back from when one with the same key opens, as its typed draft does;
   *  with `when`, only where it says so as the composer closes. */
  keep?: Keep
  onError: (text: string) => void
}) {
  const images = usePwCodeComposerImages<File>({
    api,
    machine,
    sessionId,
    messages,
    after,
    numbering,
    onError,
    describeError,
    encode,
    preview,
    release,
  })
  const { take, putBack } = useKeptImages(images, keep)
  const { add } = images
  const files = useMemo<ComposerFiles>(() => ({ accept, onAdd: add }), [add])

  return { ...images, take, putBack, files }
}

type Outgoing = Parameters<ReturnType<typeof usePwCodeComposerImages>['putBack']>[0]

/** Puts the images kept under `keep.as` back in the composer as it opens, and
 *  keeps those waiting in it there as it closes. They are saved with the
 *  session already, so they come back without being saved again. Returns
 *  the composer's `take` and `putBack`, which note the images a message
 *  refused puts back: closed in the same render, as the chat's line takes
 *  the session's place, the composer never held them in a render, and they
 *  are kept all the same. (piko 0.18 hands a sent message's images to the
 *  message itself, and gives them back by `putBack`.) */
function useKeptImages(
  images: Pick<ReturnType<typeof usePwCodeComposerImages>, 'images' | 'take' | 'restore' | 'putBack'>,
  keep: Keep | undefined,
) {
  const latest = useRef(images)
  latest.current = images
  const when = useRef(keep?.when)
  when.current = keep?.when
  const putBack = useRef<PwCodeSavedImage[]>([])
  const givenBack = useRef<Outgoing[]>([])
  const shown = images.images
  useEffect(() => {
    putBack.current = putBack.current.filter(back => !shown.some(image => image.placeholder === back.ref.placeholder))
    givenBack.current = givenBack.current.filter(back => !back.images.every(given => shown.some(image => image.placeholder === given.placeholder)))
  }, [shown])
  const { putBack: putBackImages } = images
  const giveBack = useCallback((outgoing: Outgoing) => {
    givenBack.current.push(outgoing)
    putBackImages(outgoing)
  }, [putBackImages])
  const { take: takeImages } = images
  const take = useCallback(async () => {
    const taken = await takeImages()
    return {
      saved: taken.saved,
      settle: (sent: boolean) => {
        if (!sent) putBack.current.push(...taken.saved)
        taken.settle(sent)
      },
    }
  }, [takeImages])
  const store = keep?.in
  const key = keep?.as
  useEffect(() => {
    if (!store || key === undefined) return
    let unrestored = store.get(key)
    store.delete(key)
    void unrestored?.then(saved => {
      if (!unrestored) return
      unrestored = undefined
      latest.current.restore(saved)
    })
    return () => {
      // Closed again before they came back, they are kept with the rest.
      const earlier = unrestored
      unrestored = undefined
      const unshown = putBack.current
      putBack.current = []
      const given = givenBack.current
      givenBack.current = []
      if (when.current && !when.current()) {
        if (earlier) store.set(key, earlier)
        return
      }
      // Those given back are saved already: what each saved them as.
      const givenSaved = Promise.all(given.map(async (g): Promise<PwCodeSavedImage[]> => {
        const r = await g.saved().catch(() => null)
        return r && 'saved' in r ? r.saved : []
      })).then(sets => sets.flat())
      const waiting = latest.current.take().then(async ({ saved, settle }) => {
        settle(true)
        const back = [...unshown, ...await givenSaved]
        const kept = back.filter((b, i) => back.findIndex(o => o.ref.placeholder === b.ref.placeholder) === i)
        return [...kept.filter(b => !saved.some(image => image.ref.placeholder === b.ref.placeholder)), ...saved]
      })
      store.set(key, earlier ? Promise.all([earlier, waiting]).then(sets => sets.flat()) : waiting)
    }
  }, [store, key])
  return { take, putBack: giveBack }
}
