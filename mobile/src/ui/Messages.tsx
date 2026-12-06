import { MessageText } from './MessageText';
import { useMemo, useRef, useState } from 'react';
import { FlatList, Pressable, StyleSheet, Text, View } from 'react-native';
import type { Tool, TranscriptEntry } from '../runtime';
import { WorkingBubble } from './WorkingBubble';
import { ChatMarkdown } from './ChatMarkdown';
import { c } from './theme';

function ToolSummary({ tools }: { tools: readonly Tool[] }) {
  const [expanded, setExpanded] = useState(false);
  return <View>
    <Pressable accessibilityRole="button" accessibilityState={{ expanded }} onPress={() => setExpanded(!expanded)} style={s.tools}>
      <Text style={s.cut}>Used {tools.length} {tools.length === 1 ? 'tool' : 'tools'} {expanded ? '⌄' : '›'}</Text>
    </Pressable>
    {expanded && tools.map((tool, index) => <Text selectable key={index} style={s.cut}>{[tool.name, tool.target, tool.status].filter(Boolean).join(' · ')}</Text>)}
  </View>;
}

function conversationRows(entries: readonly TranscriptEntry[]) {
  const rows: TranscriptEntry[] = [];
  let pending: Tool[] = [];
  for (const entry of entries) {
    if (entry.role === 'assistant') pending.push(...entry.tools);
    if (!entry.text.trim()) continue;
    if (entry.role === 'user' && pending.length) {
      rows.push({ id: 'tools-' + entry.id, role: 'assistant', text: '', tools: pending });
      pending = [];
    }
    rows.push({ ...entry, tools: pending });
    pending = [];
  }
  if (pending.length) rows.push({ id: 'latest-tools', role: 'assistant', text: '', tools: pending });
  return rows;
}

/** The session as a conversation: your prompts on the right, replies on the left. */
export function Messages({ entries, stale, working, emptyLabel, loadOlder, loadingOlder, olderError }: { entries: readonly TranscriptEntry[]; stale?: string; working?: string; emptyLabel?: string; loadOlder?: () => void; loadingOlder?: boolean; olderError?: string }) {
  const ref = useRef<FlatList<TranscriptEntry>>(null);
  const [showLatest, setShowLatest] = useState(false);
  const rows = useMemo(() => conversationRows(entries).reverse(), [entries]);
  const dragging = useRef(false);
  const footer = loadOlder ? <Pressable accessibilityRole="button" disabled={loadingOlder} onPress={loadOlder} style={s.tools}>
    <Text style={s.stale}>{loadingOlder ? 'Loading older messages…' : olderError ? 'Retry loading older messages' : 'Load older messages'}</Text>
  </Pressable> : undefined;
  // The list is always inverted. It used to switch to inverted when the first rows arrived, which
  // flipped a mounted list: the conversation showed at the top, then jumped to the bottom.
  if (!rows.length && !working) return <View style={s.list}><View style={s.content}>
    <Text style={s.stale}>{emptyLabel ?? 'Waiting for the conversation…'}</Text>
    {footer ?? (stale ? <Text style={s.stale}>{stale}</Text> : undefined)}
  </View></View>;
  return <View style={s.list}><FlatList ref={ref} inverted data={rows} keyExtractor={entry => entry.id}
    contentContainerStyle={s.content} maintainVisibleContentPosition={{ minIndexForVisible: 0, autoscrollToTopThreshold: 40 }}
    onScrollBeginDrag={() => { dragging.current = true; }}
    onEndReachedThreshold={0.25} onEndReached={() => {
      if (!dragging.current || loadingOlder || olderError || !loadOlder) return;
      dragging.current = false;
      loadOlder();
    }}
    onScroll={e => setShowLatest(e.nativeEvent.contentOffset.y > 40)} scrollEventThrottle={100}
    ListHeaderComponent={working ? <WorkingBubble name={working} /> : undefined}
    ListFooterComponent={footer ?? (stale ? <Text style={s.stale}>{stale}</Text> : undefined)}
    renderItem={({item: e}) => e.role === 'user'
      ? <MessageText key={e.id} style={s.me}>{e.text}</MessageText>
      : <View key={e.id} style={s.agent}>
          {e.tools.length > 0 && <ToolSummary tools={e.tools} />}
          {e.text ? <View style={s.reply}><ChatMarkdown text={e.text} /></View> : null}
          {e.truncated ? <Text style={s.cut}>Message truncated.</Text> : null}
        </View>}
  />{showLatest && <Pressable accessibilityLabel="Jump to latest reply" accessibilityRole="button" style={s.latest} onPress={() => ref.current?.scrollToOffset({offset: 0, animated: true})}>
    <Text style={{color: c.text}}>↓</Text></Pressable>}</View>;
}

const s = StyleSheet.create({
  list: { flex: 1 },
  content: { padding: 12, gap: 10 },
  me: { alignSelf: 'flex-end', maxWidth: '82%', backgroundColor: c.accent, color: c.ground, paddingHorizontal: 13, paddingVertical: 9, borderRadius: 18, borderBottomRightRadius: 4, fontSize: 15, lineHeight: 20, overflow: 'hidden' },
  agent: { alignSelf: 'flex-start', maxWidth: '100%', gap: 6 },
  reply: { maxWidth: '100%' },
  tools: { paddingVertical: 8 },
  latest: { alignSelf: 'center', borderRadius: 22, width: 44, height: 44, alignItems: 'center', justifyContent: 'center', backgroundColor: c.raised },
  stale: { color: c.faint, fontSize: 12, textAlign: 'center' },
  cut: { color: c.faint, fontSize: 12 },
});
