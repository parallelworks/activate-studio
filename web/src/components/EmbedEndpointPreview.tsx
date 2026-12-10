import { Switch } from '@parallelworks/ui'

/**
 * Feature previews, embedding models from an endpoint: the switch (its value
 * is the Settings form's embedEndpointPreview, saved with the section). On,
 * Settings, Indexing has the Embedding model tab and Building offers its
 * models; off, the Studio embeds with its own model, and an endpoint already
 * saved is kept for when it is on again.
 */
export function EmbedEndpointPreview({ checked, onChange }: { checked: boolean; onChange: (on: boolean) => void }) {
  return (
    <div className="embed-endpoint-preview" data-testid="embed-endpoint-preview">
      <div className="access-switch">
        <Switch checked={checked} onCheckedChange={onChange} onLabel="On" offLabel="Off" aria-label="Embedding models from an endpoint" />
        <span>Embedding models from an endpoint</span>
      </div>
      <p className="muted view-sub">
        Lets search by meaning use a model served by an OpenAI-compatible endpoint, such as OpenRouter or a model server on
        this computer, set up under Settings, Indexing, Embedding model. Each library then picks its model under Building.
        Off, every library uses the Studio's own model; an endpoint already saved is kept.
      </p>
    </div>
  )
}
