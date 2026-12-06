import { groupReactions } from '../runtime/chat-room';
import { ChatReaction } from './ChatReaction';
import { hasSavedConversations } from '../runtime/mailbox/conversations';
import { ConversationMessages } from './ConversationMessages';
import { useKeyboardVisible } from './useKeyboardVisible';
import { ChatActivity } from './ChatActivity';
import { useEffect, useRef, useState } from 'react';
import { Platform, Pressable, ScrollView, StyleSheet, Text, View, type ScrollViewInstance } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { usePartyline, type ChatMessage } from '../runtime';
import { WorkingBubble } from './WorkingBubble';
import { Composer } from './Composer';
import { Avatar, Empty, LargeTitle } from './parts';
import { c, clock } from './theme';
import { ChatMarkdown } from './ChatMarkdown';
import { HistoryStatus } from './HistoryStatus';

/** "#12 claude" → claude; the person's own messages have no engine. */
const engineOf = (m: ChatMessage) => (m.own ? 'you' : (m.name.match(/(claude|codex|gemini)/i)?.[1] ?? m.name).toLowerCase());

/** The room each computer's sessions share with you, with a box to write to it. */
export function ChatScreen() {
  const app = usePartyline();
  const keyboardVisible = useKeyboardVisible();
  const rooms = app.computers.filter(k => app.chatSync?.[k.id] || app.chat.some(m => m.computerId === k.id) || k.connection === 'connected' || hasSavedConversations(app, k.id));
  const [picked, setPicked] = useState<string | undefined>();
  const room = rooms.find(k => k.id === picked) ?? rooms[0];
  const messages = room ? app.chat.filter(m => m.computerId === room.id) : [];
  const reactions = groupReactions(messages);
  const ref = useRef<ScrollViewInstance>(null);
  const position = useRef({ room: room?.id, atEnd: true });
  useEffect(() => { position.current = { room: room?.id, atEnd: true }; }, [room?.id]);
  return <SafeAreaView edges={['top']} style={s.screen}>
    {!keyboardVisible ? <LargeTitle>Chat</LargeTitle> : null}
    {rooms.length > 1 ? <View style={s.chips}>{rooms.map(k => <Pressable key={k.id} accessibilityRole="tab" accessibilityState={{ selected: k.id === room?.id }}
      onPress={() => setPicked(k.id)} style={[s.chip, k.id === room?.id && s.chipOn]}><Text style={[s.chipText, k.id === room?.id && { color: c.ground }]}>{k.name}</Text></Pressable>)}</View> : null}
    {room && !keyboardVisible ? <ChatActivity computer={room} room={app.chatRooms?.[room.id]} sessions={app.sessions} messages={messages} /> : null}
    {room && app.chatSync?.[room.id]?.stale ? <HistoryStatus at={app.chatSync[room.id].receivedAt} connected={room.connection === 'connected'} /> : null}
    <View style={s.body}>
      {room && hasSavedConversations(app, room.id) ? <ConversationMessages computer={room.id} conversation="chat" /> : <ScrollView key={room?.id} ref={ref} contentContainerStyle={s.list} keyboardDismissMode={Platform.OS === 'ios' ? 'interactive' : 'on-drag'} keyboardShouldPersistTaps="handled" scrollEventThrottle={80}
        onScroll={event => { const { contentOffset, layoutMeasurement, contentSize } = event.nativeEvent; position.current.atEnd = contentOffset.y + layoutMeasurement.height >= contentSize.height - 80; }}
        onContentSizeChange={() => { if (position.current.atEnd) ref.current?.scrollToEnd({ animated: false }); }}>
        {!room ? <Empty>Pair a computer to see its chat room.</Empty> : messages.length === 0 ? <Empty>No messages yet.</Empty> : null}
        {messages.map(m => <View key={m.id} style={[s.msg, m.own && s.outgoing]}>
          {!m.own && <Avatar engine={engineOf(m)} size={30} />}
          <View style={[s.main, m.own && s.ownBubble]}>
            <Text><Text style={s.name}>{m.own ? 'you' : m.name}</Text><Text style={s.time}>{`  ${clock(Date.parse(m.at))}`}</Text></Text>
            <ChatMarkdown text={m.text} />
            <ChatReaction glyphs={reactions.get(m.seq ?? 0)} computer={m.computerId} seq={m.seq} />
          </View>
        </View>)}
        {room?.connection === 'connected' && app.chatRooms?.[room.id]?.members.filter(member =>
          app.sessions.some(session => session.computerId === room.id && session.key === member.key && !session.cached && session.state === 'working')
        ).map(member => <WorkingBubble key={member.key} name={member.name} />)}
      </ScrollView>}
      {room ? <Composer key={'composer:' + room.id} computerId={room.id} pane="chat" placeholder="Message the room…" /> : null}
    </View>
  </SafeAreaView>;
}

const s = StyleSheet.create({
  screen: { flex: 1, backgroundColor: c.ground },
  body: { flex: 1 },
  chips: { flexDirection: 'row', gap: 6, paddingHorizontal: 16, paddingBottom: 8 },
  chip: { borderRadius: 999, paddingHorizontal: 12, minHeight: 34, justifyContent: 'center', backgroundColor: c.raised },
  chipOn: { backgroundColor: c.text },
  chipText: { color: c.muted, fontSize: 13, fontWeight: '600' },
  list: { paddingHorizontal: 16, paddingBottom: 12, gap: 12 },
  msg: { flexDirection: 'row', gap: 10 },
  outgoing: { alignSelf: 'flex-end', maxWidth: '85%' },
  ownBubble: { paddingVertical: 7, paddingHorizontal: 12, borderRadius: 16, borderBottomRightRadius: 4, backgroundColor: c.raised },
  main: { flex: 1, minWidth: 0 },
  name: { color: c.text, fontSize: 13, fontWeight: '700' },
  time: { color: c.faint, fontSize: 11 },
});
