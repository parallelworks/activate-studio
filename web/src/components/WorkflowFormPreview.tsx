import { useMemo } from 'react'
import { Callout } from '@parallelworks/ui'
import { DynamicForm, initializeValues, resolveFormLayout } from '@parallelworks/ui/form'
import { useWorkflowFields } from './WorkflowFields'

/** A workflow's inputs in the platform's form shape. */
export type FormJson = Record<string, unknown>

const LAYOUT_ISSUE = {
  unknown_field: 'names a field that is not an input here',
  duplicate_field: 'places a field a second time',
  invalid_node: 'is not a valid layout node',
}

/**
 * Layout faults the schema cannot see, for the form and each group in it:
 * the form library then drops that layout and draws the fields in order.
 */
function layoutNotes(form: FormJson, scope = 'the form'): string[] {
  const names = Object.keys(form).filter(k => !k.startsWith('$'))
  const layout = (form.$meta as { layout?: unknown } | undefined)?.layout
  const issues = layout === undefined ? [] : resolveFormLayout(layout, names).issues
  return [
    ...issues.map(i => `The layout of ${scope}, at ${['layout', ...i.path].join('.')}, ${LAYOUT_ISSUE[i.code]}.`),
    ...names.flatMap(k => {
      const f = form[k] as { type?: string; label?: string; options?: unknown } | null
      return f?.type === 'object' && f.options && typeof f.options === 'object' && !Array.isArray(f.options)
        ? layoutNotes(f.options as FormJson, `"${f.label || k}"`)
        : []
    }),
  ]
}

/** The form a run of a workflow file asks for, as the Workflows page draws it. */
export function WorkflowFormPreview({ form }: { form: FormJson }) {
  const fields = useWorkflowFields()
  const initial = useMemo(() => { try { return initializeValues(form, {}) ?? {} } catch { return {} } }, [form])
  const notes = useMemo(() => layoutNotes(form), [form])
  return (
    <div className="viewer-body">
      <p className="muted">A preview of the form a run shows. Nothing here is submitted.</p>
      {notes.length > 0 && (
        <Callout tone="warning" className="dag-schema-warn" title="Part of this form is drawn without its layout.">
          <ul>{notes.map(n => <li key={n}>{n}</li>)}</ul>
        </Callout>
      )}
      <div className="wf-form">
        <DynamicForm formJSONs={form} initialValues={initial} fields={fields} workflowForm labelPosition="left" contextKey="preview" allowLayoutCSS />
      </div>
    </div>
  )
}
