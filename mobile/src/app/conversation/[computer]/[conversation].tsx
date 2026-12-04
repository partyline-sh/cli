import { usePartyline } from '../../../runtime';
import { sessionConversation } from '../../../runtime/mailbox/conversations';
import { AgentSessionScreen } from '../../../ui/AgentSessionScreen';
import { Composer } from '../../../ui/Composer';
import { router, useLocalSearchParams } from 'expo-router';
import { KeyboardAvoidingView, Platform, Pressable, Text } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { ConversationMessages } from '../../../ui/ConversationMessages';
import { c } from '../../../ui/theme';
export default function ConversationRoute() {
  const { computer, conversation } = useLocalSearchParams<{ computer: string; conversation: string }>();
  const app = usePartyline(), host = app.computers.find(c => c.id === computer);
  const session = app.sessions.find(s => s.computerId === computer && sessionConversation(s) === conversation && !s.cached);
  if (session && host?.connection === 'connected') return <AgentSessionScreen computer={computer} pane={session.pane} />;
  return <SafeAreaView style={{ flex: 1, backgroundColor: c.ground }}>
    <Pressable accessibilityRole="button" accessibilityLabel="Back" style={{ padding: 14 }} onPress={() => router.canGoBack() ? router.back() : router.replace('/')}><Text style={{ color: c.accent }}>‹ Conversations</Text></Pressable>
    <Text style={{ color: c.text, paddingHorizontal: 14 }}>{host?.name} · {session?.title ?? conversation}</Text>
    <KeyboardAvoidingView style={{ flex: 1 }} behavior={Platform.OS === 'ios' ? 'padding' : 'height'}>
    <ConversationMessages computer={computer} conversation={conversation} />
    {host?.connection === 'connected' && (session || conversation === 'chat') ? <Composer placeholder="Message…" computerId={computer} pane={session?.pane ?? 'chat'} shell={false} conversation={conversation !== 'chat'} /> : null}
    </KeyboardAvoidingView>
  </SafeAreaView>;
}
