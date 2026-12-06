import { ConversationMessages } from './ConversationMessages';
import { sessionConversation, hasSavedConversations } from '../runtime/mailbox/conversations';
import { router } from 'expo-router';
import { KeyboardAvoidingView, Platform, Pressable, StyleSheet, Text, View } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { paneKey, usePartyline } from '../runtime';
import { agentDeliveryLabel, agentSessionAdapter, simpleConversation } from '../runtime/agent-session';
import { Messages } from './Messages';
import { Composer } from './Composer';
import { MotionGate } from './motion';
import { Signal } from './Signal';
import { c, clock } from './theme';
import { savedViewLabel } from './HistoryStatus';

const stateLabel = { waiting: 'waiting on you', working: 'working', idle: 'idle' } as const;

export function AgentSessionScreen({ computer, pane }: { computer: string; pane: string }) {
  const app = usePartyline();
  const session = app.sessions.find(s => s.computerId === computer && s.pane === pane);
  const host = app.computers.find(h => h.id === computer);
  const snapshot = app.panes[paneKey(computer, pane)];
  const engine = session?.engine ?? 'the session';
  const deliveries = app.deliveries.filter(d => d.computerId === computer && d.pane === pane && d.target === session?.agentTarget);
  const conversation = simpleConversation(agentSessionAdapter(engine), snapshot, deliveries);
  const savedConversation = session && sessionConversation(session);
  const saved = hasSavedConversations(app, computer) && savedConversation;
  const received = snapshot?.transcript?.receivedAt;
  const connected = host?.connection === 'connected';
  const live = connected && !snapshot?.cached && snapshot?.transcriptSupported && !!snapshot.transcript;
  const working = connected && !session?.cached && session?.state === 'working' ? engine : undefined;
  const refreshing = connected && (snapshot?.stale || snapshot?.transcriptRefreshing) && !snapshot?.refreshError;
  const status = snapshot?.cached && received ? savedViewLabel(received, connected) + (snapshot.refreshError ? ` · ${snapshot.refreshError}` : '') : !connected ? `Waiting for ${host?.name ?? 'the computer'} to reconnect` : snapshot?.refreshError
    ?? (refreshing ? 'Updating conversation…' : received ? `Updated ${clock(received)}` : 'Loading session…');
  const reader = <Messages entries={conversation.entries}
    loadOlder={connected && !session?.cached && snapshot?.transcript?.conversation && (snapshot.transcript.entries[0]?.index || snapshot.olderError)
      ? () => app.loadOlder?.(computer, pane) : undefined}
    loadingOlder={snapshot?.loadingOlder} olderError={snapshot?.olderError} emptyLabel={conversation.notice} working={working} />;
  return <MotionGate active={connected && !snapshot?.cached}>
    <SafeAreaView edges={['top', 'bottom']} style={s.screen}>
      <View style={s.bar}>
        <Pressable accessibilityRole="button" accessibilityLabel="Back" hitSlop={12} onPress={() => router.canGoBack() ? router.back() : router.replace('/')}><Text style={s.back}>‹</Text></Pressable>
        <View style={s.title}>
          <Text numberOfLines={1} style={s.name}>{session?.title ?? pane}</Text>
          <Text numberOfLines={1} style={s.where}>{[session?.engine, host?.name, session?.cached ? 'saved' : session ? session.state === 'working' ? undefined : stateLabel[session.state] : 'loading'].filter(Boolean).join(' · ')}</Text>
        </View>
      </View>
      <KeyboardAvoidingView style={s.body} behavior={Platform.OS === 'ios' ? 'padding' : 'height'}>
        {(refreshing || !connected || snapshot?.refreshError) && <View style={s.refresh} accessibilityLiveRegion="polite">
          <Signal mode={refreshing ? 'active' : !connected ? 'offline' : snapshot?.refreshError ? 'blocked' : 'confirmed'} />
          <Text style={s.refreshText}>{status}{received && !snapshot?.cached && (refreshing || !connected || snapshot?.refreshError) ? ` · showing output from ${clock(received)}` : ''}</Text>
          {connected && app.refreshSession ? <Pressable accessibilityRole="button" accessibilityLabel="Refresh session output" disabled={refreshing}
            onPress={() => app.refreshSession?.(computer, pane)} style={s.refreshButton}><Text style={[s.refreshAction, refreshing && { opacity: .4 }]}>{snapshot?.refreshError ? 'Retry' : 'Refresh'}</Text></Pressable> : null}
        </View>}
        {saved ? <ConversationMessages computer={computer} conversation={saved} working={working} emptyLabel={conversation.notice} liveView={live ? reader : undefined} /> : reader}
        <Composer key={session?.agentTarget ?? 'managed'} shell={false} conversation deliveryLabel={d => agentDeliveryLabel(agentSessionAdapter(engine), d, snapshot, connected && session?.state === 'working')} computerId={computer} pane={pane} placeholder={`Message ${engine}…`} />
      </KeyboardAvoidingView>
    </SafeAreaView>
  </MotionGate>;
}

const s = StyleSheet.create({
  screen: { flex: 1, backgroundColor: c.ground }, body: { flex: 1 },
  bar: { flexDirection: 'row', alignItems: 'center', gap: 8, paddingHorizontal: 12, paddingBottom: 8, borderBottomWidth: StyleSheet.hairlineWidth, borderBottomColor: c.line },
  back: { color: c.accent, fontSize: 32, lineHeight: 34, width: 28 },
  title: { flex: 1, alignItems: 'center', minWidth: 0 }, name: { color: c.text, fontSize: 16, fontWeight: '700' }, where: { color: c.muted, fontSize: 12 },
  refresh: { flexDirection: 'row', alignItems: 'center', gap: 6, paddingHorizontal: 10, minHeight: 34 },
  refreshText: { flex: 1, color: c.muted, fontSize: 11 },
  refreshButton: { paddingHorizontal: 8, paddingVertical: 9 },
  refreshAction: { color: c.accent, fontSize: 12 },
});
