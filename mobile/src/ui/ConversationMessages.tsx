import { groupReactions, readReaction } from '../runtime/chat-room';
import { ChatReaction } from './ChatReaction';
import { useCallback, useState, type ReactNode } from 'react';
import { useFocusEffect } from 'expo-router';
import { Alert, Pressable, FlatList, StyleSheet, Text, View } from 'react-native';
import { usePartyline } from '../runtime';
import { conversationRows, roomMetadata, sessionConversation } from '../runtime/mailbox/conversations';
import { WorkingBubble } from './WorkingBubble';
import { Avatar } from './parts';
import { ChatMarkdown } from './ChatMarkdown';
import { c } from './theme';
export function ConversationMessages({ computer, conversation, working, emptyLabel, liveView }: { computer: string; conversation: string; working?: string; emptyLabel?: string; liveView?: ReactNode }) {
  const app = usePartyline(), state = app.mailboxes?.[computer];
  const rows = conversationRows(app, computer, conversation);
  const reactions = groupReactions(conversation === 'chat' ? [...app.chat.filter(m => m.computerId === computer), ...rows.flatMap(({ message }) => {
    if (!message) return [];
    // Mailbox v1 reserves title for display metadata. Older phones can still read the event text.
    const target = /^Reaction to #([1-9][0-9]*)$/.exec(message.title ?? '');
    if (target) return [readReaction(Number(target[1]), /^Reacted (\S+) to #/.exec(message.text)?.[1])];
    return [];
  })] : []);
  const fallback = state?.fallback;
  const active = app.sessions.find(session => session.computerId === computer && sessionConversation(session) === conversation);
  const snapshot = active && app.panes?.[`${computer}:${active.pane}`];
  const live = snapshot && !snapshot.cached ? snapshot.transcript : undefined;
  const transcript = live ?? fallback?.screens.find(screen => sessionConversation(screen.session) === conversation)?.transcript;
  const earlier = conversation === 'chat' ? fallback?.chat?.messages.map(m => ({ id: m.id, text: m.text, own: m.own }))
    : transcript?.entries.map(m => ({ id: m.id, text: m.text, own: m.role === 'user' }));
  const pref = state?.preferences?.[conversation];
  const revision = JSON.stringify(rows.flatMap(row => row.message ? [[row.message.id, row.message.rev]] : []));
  const [error, setError] = useState('');
  useFocusEffect(useCallback(() => {
    const read = Object.fromEntries(JSON.parse(revision) as [string, number][]);
    void app.readConversation?.(computer, conversation, read).catch(() => setError('Read position could not be saved.'));
  }, [computer, conversation, revision])); // eslint-disable-line react-hooks/exhaustive-deps
  return <View style={s.body}>
    <View style={s.status}>
      <Text style={s.muted}>{state?.syncedAt ? `Last synced ${new Date(state.syncedAt).toLocaleString()}` : 'Showing saved messages. Waiting for sync.'}</Text>
      {state?.error || error ? <Text style={s.muted}>{state?.error || error}</Text> : null}
      <Pressable accessibilityRole="button" onPress={() => { void app.muteConversation?.(computer, conversation, !pref?.muted).catch(() => Alert.alert('Mute could not be saved', 'Connect this computer and retry.')); }}>
        <Text style={{ color: c.accent }}>{pref?.muted ? 'Unmute alerts' : 'Mute alerts'}{pref?.pending ? ' · waiting for computer' : ''}</Text>
      </Pressable>
    </View>
    {liveView ? rows.filter(row => !row.message || row.message.kind === 'gap').map(row =>
      <Text key={row.key} style={s.muted}>{row.notice ?? `Message unavailable. ${row.message?.text}`}</Text>) : null}
    {liveView ?? <FlatList data={rows.slice().reverse()} inverted={rows.length > 0} keyExtractor={row => row.key} contentContainerStyle={s.messages}
      maintainVisibleContentPosition={{ minIndexForVisible: 0, autoscrollToTopThreshold: 40 }}
      ListHeaderComponent={working ? <WorkingBubble name={working} /> : undefined}
      ListFooterComponent={<>
      {!rows.some(row => row.message) && earlier?.length ? <View style={{ gap: 12 }}><Text style={s.muted}>{live ? 'Live view · waiting for saved history.' : 'Earlier cache · incomplete, read-only.'} This does not confirm delivery.</Text>{earlier.map(m => <View key={m.id} style={[s.row, m.own && s.outgoing]}>{!m.own ? <Avatar engine={conversation.split(':')[0]} size={30} /> : null}<View style={[s.text, m.own && s.bubble]}><ChatMarkdown text={m.text} /></View></View>)}</View> : !rows.length ? <Text style={s.muted}>{emptyLabel ?? 'No saved messages yet.'}</Text> : null}
      </>} renderItem={({ item: row }) => {
        const m = row.message;
        if (!m || m.kind === 'gap') return <Text key={row.key} style={s.muted}>{m ? `Message unavailable. ${m.text}` : `Computer mailbox: ${row.notice}`}</Text>;
        // Room envelopes do not carry sender metadata. Use authenticated live/cache metadata when available.
        const chat = conversation === 'chat' ? roomMetadata(app, computer, m.id) : undefined;
        const own = m.kind === 'user' || chat?.own;
        return <View key={row.key} style={[s.row, own && s.outgoing]}>
          {!own ? <Avatar engine={m.engine ?? chat?.name ?? 'agent'} size={30} /> : null}
          <View style={[s.text, own && s.bubble]}><ChatMarkdown text={m.text} />
            {conversation === 'chat' ? <ChatReaction glyphs={reactions.get(Number(m.id))} computer={computer} seq={Number(m.id)} /> : null}
          </View>
        </View>;
      }} />}
  </View>;
}
const s = StyleSheet.create({
  body: { flex: 1 }, status: { padding: 12, gap: 6 }, muted: { color: c.muted, fontSize: 12 },
  messages: { padding: 12, gap: 12 }, row: { flexDirection: 'row', gap: 10 }, text: { flex: 1, minWidth: 0 },
  outgoing: { alignSelf: 'flex-end', maxWidth: '85%' }, bubble: { backgroundColor: c.raised, borderRadius: 16, padding: 12 },
});
