import { atom, read, update } from 'claude-code'
import type { EngineInterface, Register } from 'claude-code'

import type { Entry, EntryKind } from '../types'
import { clean, fit, hhmmss, readOptions, toolsLabel, wrap } from './lib'

const PANE = 'teleprompter-timeline'

// Bump the shape tag when Entry's fields change: older stored values are declined.
const entries = atom({ plugin: 'teleprompter', key: 'entries' } as const, [], { shape: 'entries-1' })
const cursor = atom({ plugin: 'teleprompter', key: 'cursor' } as const, -1)
const hidden = atom({ plugin: 'teleprompter', key: 'hidden' } as const, false)
const expanded = atom({ plugin: 'teleprompter', key: 'expanded' } as const, false)

type $ = EngineInterface

const HELP = [
  "Teleprompter: pinned strip above the prompt with Claude's narration.",
  '/tele             show/hide         /tele list    timeline pane',
  '/tele prev|next   step one entry    /tele live    follow the newest',
  '/tele first       oldest entry      /tele clear   empty the timeline',
  '/tele export      write ./teleprompter-<time>.md',
  'From the prompt (default): ctrl+up / alt+up older · ctrl+down / alt+down newer',
  'Bind more in ~/.claude/keybindings.json (see README). ctrl+x ctrl+a collapses the band.',
  'Strip focused (ctrl+x tab): k older · j newer · g live · e expand · t list · x hide',
].join('\n')

// ---------- navigation (top-level: the validator traces `$` only into these) ----------
function indexOf(list: readonly Entry[], cur: number): number {
  return cur < 0 ? list.length - 1 : Math.max(0, list.findIndex(x => x.id === cur))
}

async function step($: $, delta: number): Promise<void> {
  const list = await read($, entries)
  if (!list.length) return
  const i = Math.min(list.length - 1, Math.max(0, indexOf(list, await read($, cursor)) + delta))
  // Stepping forward onto the newest re-arms LIVE; stepping back pins.
  const target = list[i]
  if (!target) return
  await update($, cursor, () => (delta > 0 && i === list.length - 1 ? -1 : target.id))
}

async function live($: $): Promise<void> {
  await update($, cursor, () => -1)
}

async function first($: $): Promise<void> {
  const list = await read($, entries)
  const head = list[0]
  if (head) await update($, cursor, () => head.id)
}

async function setHidden($: $, v: boolean): Promise<void> {
  // Session-only on purpose: a stray `x` must not hide the strip forever.
  await update($, hidden, () => v)
}

async function toggle($: $): Promise<void> {
  await setHidden($, !(await read($, hidden)))
}

async function toggleExpanded($: $): Promise<void> {
  await update($, expanded, v => !v)
}

async function jump($: $, id: number): Promise<void> {
  const list = await read($, entries)
  await update($, cursor, () => (id === list.at(-1)?.id ? -1 : id))
}

async function openList($: $, focus: boolean): Promise<void> {
  await $.ui.open({ id: PANE, title: 'Teleprompter · timeline', ...(focus ? { focus: true as const } : {}) })
}

async function push($: $, max: number, text: string, tools: string[], kind: EntryKind, agent?: string): Promise<void> {
  const body = clean(text)
  if (!body) return
  const at = await $.clock.now()
  await update($, entries, list => {
    const id = (list.at(-1)?.id ?? 0) + 1
    const e: Entry = { id, at, text: body, tools, kind, ...(agent ? { agent } : {}) }
    return [...list, e].slice(-max)
  })
}

export const register: Register = (on, options) => {
  const opt = readOptions(options)

  // ---------- lifecycle ----------
  on('session.start', async ($, e, next) => {
    await $.command.register({
      name: 'tele',
      description: 'Teleprompter: show/hide, prev|next|live|first, list, clear, export, help',
    })
    // Started by `ctp split`: the strip is already on top, so stay out of the way.
    const underCtp = (await $.env.get('CTP_STRIP')) === '1'
    await update($, hidden, () => opt.startHidden || underCtp)

    // Loaded mid-session (or after a reload with an empty timeline): seed from
    // the transcript so the strip is not blank until the next step.
    if ((await read($, entries)).length === 0) {
      try {
        const msgs = await $.session.messages({ last: 300 })
        if (!('deny' in msgs)) {
          const past: Entry[] = []
          for (const m of msgs) {
            if (m.role !== 'assistant') continue
            const body = clean(m.text ?? '')
            if (!body) continue
            const tools = (m.toolUses ?? []).map(t => t.tool)
            if (!tools.length && !opt.includeFinal) continue
            past.push({ id: past.length + 1, at: 0, text: body, tools, kind: 'past' })
          }
          if (past.length) await update($, entries, () => past.slice(-opt.maxEntries))
        }
      } catch {
        // No transcript to read (headless, test): start empty.
      }
    }
    return next(e)
  })

  // ---------- capture: one entry per model step that said something ----------
  on('turn.step', async function* ($, e, next) {
    const r = yield* next(e)
    try {
      const isSub = e.agentId !== undefined
      const isFinal = r.toolUses.length === 0
      if (r.answer.trim() && (!isSub || opt.includeSubagents) && (!isFinal || opt.includeFinal)) {
        await push($, opt.maxEntries, r.answer, r.toolUses.map(t => t.name), isFinal ? 'final' : 'note', e.agentId)
      }
    } catch {
      // Never let the strip break a turn.
    }
    return r
  })

  // ---------- /tele ----------
  on('command.run', { command: 'tele' }, async ($, e) => {
    const [verb = '', ...rest] = e.args.trim().split(/\s+/).filter(Boolean)
    switch (verb.toLowerCase()) {
      case '':
      case 'toggle':
        await toggle($)
        return { text: `Teleprompter ${(await read($, hidden)) ? 'hidden' : 'shown'}.` }
      case 'on':
      case 'show':
        await setHidden($, false)
        return { text: 'Teleprompter shown.' }
      case 'off':
      case 'hide':
        await setHidden($, true)
        return { text: 'Teleprompter hidden.' }
      case 'prev':
      case 'back':
        await step($, -Math.max(1, Number(rest[0]) || 1))
        return { text: 'Teleprompter: older.' }
      case 'next':
        await step($, Math.max(1, Number(rest[0]) || 1))
        return { text: 'Teleprompter: newer.' }
      case 'live':
      case 'last':
        await live($)
        return { text: 'Teleprompter: following live.' }
      case 'first':
        await first($)
        return { text: 'Teleprompter: oldest entry.' }
      case 'list':
      case 'pane':
      case 'timeline':
        await openList($, false)
        return { text: 'Teleprompter timeline opened.' }
      case 'clear':
        await update($, entries, () => [])
        await live($)
        return { text: 'Teleprompter timeline cleared.' }
      case 'export': {
        const list = await read($, entries)
        const now = await $.clock.now()
        const d = new Date(now)
        const ymd = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
        const name = `teleprompter-${ymd}_${hhmmss(now).replace(/:/g, '-')}.md`
        const md = [
          '# Teleprompter timeline',
          '',
          ...list.map(x =>
            [`## #${x.id} ${hhmmss(x.at)} ${x.kind}${x.tools.length ? ` → ${x.tools.join(', ')}` : ''}`.trim(), '', x.text, ''].join('\n'),
          ),
        ].join('\n')
        await $.fs.write(name, md)
        return { text: `Teleprompter: ${list.length} entries written to ${name}.` }
      }
      default:
        return { text: HELP }
    }
  })

  // ---------- the strip ----------
  on('ui.render', { component: 'AbovePrompt' }, async ($, e, next) => {
    if (e.props.hasSurvey || (await read($, hidden))) return next(e)
    const list = await read($, entries)
    const cur = await read($, cursor)
    const isExp = await read($, expanded)
    const { Box, Text, Button } = $.ui.resolve(e)
    const c = opt.colors
    const width = Math.max(20, e.props.bodyColumns - 2)
    const rows = isExp ? Math.max(opt.rows, e.props.maxRows - 1) : opt.rows

    const i = list.length ? indexOf(list, cur) : -1
    const entry = i >= 0 ? list[i] : undefined
    const isLive = cur < 0
    const newer = i >= 0 ? list.length - 1 - i : 0
    const lines = entry
      ? isExp
        ? wrap(entry.text, width)
        : fit(wrap(entry.text, width), rows, width)
      : fit([e.props.isWorking ? 'waiting for narration…' : 'no narration yet — it appears here as Claude works'], rows, width)

    const narrow = e.props.bodyColumns < 96
    const btn = (hotkey: string, label: string, short: string, onPress: () => unknown, action?: string) => (
      <Button
        key={`tp-${hotkey}`}
        hotkey={hotkey}
        plain
        dimColor
        label={narrow ? short : label}
        onPress={onPress}
        {...(action ? { action } : {})}
      />
    )

    return (
      <Box flexDirection="column" width="100%">
        <Box flexDirection="row" width="100%">
          {isLive ? (
            <Text backgroundColor={c.live} color="black" bold>
              {' LIVE '}
            </Text>
          ) : (
            <Text color={c.muted} bold>
              {'⏸ HOLD'}
            </Text>
          )}
          <Text color={c.muted}>{` ${i + 1}/${list.length}`}</Text>
          {entry?.at ? <Text dimColor>{` ${hhmmss(entry.at)}`}</Text> : null}
          {entry?.kind === 'final' ? <Text dimColor>{' answer'}</Text> : null}
          {entry?.agent ? <Text dimColor>{` agent`}</Text> : null}
          {entry?.tools.length ? <Text color={c.accent}>{` → ${toolsLabel(entry.tools)}`}</Text> : null}
          {!isLive && newer > 0 ? (
            <Text color={c.accent} bold>
              {`  +${newer} newer`}
            </Text>
          ) : null}
          <Box flexGrow={1} />
          {opt.showButtons ? (
            <Box flexDirection="row" gap={1}>
              {btn('k', 'older', '‹', () => step($, -1), opt.actions.prev)}
              {btn('j', 'newer', '›', () => step($, 1), opt.actions.next)}
              {btn('g', 'live', '⇥', () => live($), opt.actions.live)}
              {btn('e', isExp ? 'less' : 'more', '↕', () => toggleExpanded($))}
              {btn('t', 'list', '☰', () => openList($, true))}
              {btn('x', 'hide', '×', () => setHidden($, true))}
            </Box>
          ) : null}
        </Box>
        {lines.map((line, n) => (
          <Box key={`l${n}`} flexDirection="row">
            <Text color={c.accent}>{'▍'}</Text>
            <Text dimColor={!entry} wrap="truncate-end">
              {line || ' '}
            </Text>
          </Box>
        ))}
      </Box>
    )
  })

  // ---------- the timeline pane ----------
  on('ui.render', { component: 'Pane', requestId: PANE }, async ($, e) => {
    const { Box, Text, Button } = $.ui.resolve(e)
    const list = await read($, entries)
    const cur = await read($, cursor)
    const i = list.length ? indexOf(list, cur) : -1
    const c = opt.colors
    const shown = list.slice(-150)

    return (
      <Box flexDirection="column">
        <Box flexDirection="row" gap={1}>
          <Text color={c.muted}>{`${list.length} entries`}</Text>
          <Box flexGrow={1} />
          <Button key="p-k" hotkey="k" plain dimColor label="older" onPress={() => step($, -1)} />
          <Button key="p-j" hotkey="j" plain dimColor label="newer" onPress={() => step($, 1)} />
          <Button key="p-g" hotkey="g" plain dimColor label="live" onPress={() => live($)} />
        </Box>
        {list.length === 0 ? <Text dimColor>No narration yet.</Text> : null}
        {shown.map(x => {
          const isCur = list[i]?.id === x.id
          return (
            <Box key={`e${x.id}`} flexDirection="column" marginTop={1}>
              <Button key={`go-${x.id}`} plain onPress={() => jump($, x.id)}>
                <Text color={isCur ? c.live : c.accent} bold={isCur}>
                  {`${isCur ? '▶' : ' '} #${x.id}`}
                </Text>
                <Text dimColor>{` ${hhmmss(x.at)}${x.kind === 'final' ? ' answer' : ''}`}</Text>
                <Text color={c.accent}>{x.tools.length ? ` → ${toolsLabel(x.tools, 5)}` : ''}</Text>
              </Button>
              <Text dimColor={!isCur}>{x.text}</Text>
            </Box>
          )
        })}
      </Box>
    )
  })
}
