import { useState } from 'react'
import { api, V1 } from '../lib/api'
import type { Conversation, Message } from '../lib/types'
import { Icon } from './icons'
import { Field, Modal, Switch, useToast } from './ui'

export function ScheduleMeetingSheet({
  conv,
  myId,
  videoAvailable,
  onClose,
  onScheduled,
}: {
  conv: Conversation
  myId: number
  videoAvailable: boolean
  onClose: () => void
  onScheduled: (m: Message) => void
}) {
  const { toast } = useToast()
  const next = new Date()
  next.setMinutes(0, 0, 0)
  next.setHours(next.getHours() + 1)
  const pad = (n: number) => String(n).padStart(2, '0')
  const [title, setTitle] = useState(conv.kind === 'self' ? 'Meeting' : `${conv.name} meeting`)
  const [date, setDate] = useState(`${next.getFullYear()}-${pad(next.getMonth() + 1)}-${pad(next.getDate())}`)
  const [time, setTime] = useState(`${pad(next.getHours())}:${pad(next.getMinutes())}`)
  const [minutes, setMinutes] = useState(60)
  const [notes, setNotes] = useState('')
  const [video, setVideo] = useState(videoAvailable)
  const [busy, setBusy] = useState(false)

  const others = conv.members.filter(m => m.user_id !== myId && m.email)

  const submit = async () => {
    setBusy(true)
    try {
      const r = await api.post<{ message: Message }>(`${V1}/conversations/${conv.id}/schedule-meeting`, {
        title: title.trim() || 'Meeting',
        date,
        time,
        minutes,
        notes: notes.trim(),
        video,
      })
      toast('Meeting scheduled in Pocket Calendar')
      onScheduled(r.message)
    } catch (e) {
      toast((e as Error).message, 'err')
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal
      title="Schedule meeting"
      onClose={onClose}
      size="sm"
      footer={
        <>
          <button type="button" className="btn" onClick={onClose}>Cancel</button>
          <button type="button" className="btn primary" disabled={busy || !title.trim() || !date || !time} onClick={submit}>
            <Icon name="calendar-plus" size={14} />
            {busy ? 'Scheduling…' : 'Schedule & post'}
          </button>
        </>
      }
    >
      <div className="stack">
        <Field label="Title">
          <input value={title} onChange={e => setTitle(e.target.value)} autoFocus />
        </Field>
        <div className="row" style={{ gap: 8 }}>
          <Field label="Date">
            <input type="date" value={date} onChange={e => setDate(e.target.value)} />
          </Field>
          <Field label="Time">
            <input type="time" value={time} onChange={e => setTime(e.target.value)} />
          </Field>
          <Field label="Minutes">
            <input type="number" min={15} max={480} step={15} value={minutes} onChange={e => setMinutes(Number(e.target.value) || 60)} style={{ width: 84 }} />
          </Field>
        </div>
        {videoAvailable && (
          <label className="row" style={{ gap: 8, cursor: 'pointer' }}>
            <Switch size="sm" checked={video} onChange={setVideo} label="Video meeting" />
            <span>Add video meeting link</span>
          </label>
        )}
        {others.length > 0 && (
          <div className="small muted">
            Invites: {others.map(m => m.name || m.email).join(', ')}
          </div>
        )}
        <Field label="Notes (optional)">
          <textarea rows={2} value={notes} onChange={e => setNotes(e.target.value)} placeholder="Agenda or details" />
        </Field>
      </div>
    </Modal>
  )
}
