import { useState } from 'react';
import { Alert, Pressable, Text, View } from 'react-native';
import { usePartyline } from '../runtime';
import { c } from './theme';
/** Saved history has no send or session-resume actions. */
export function SavedMessages({ machine }: { machine: string }) {
  const app = usePartyline(), state = app.mailboxes?.[machine];
  const [expanded, setExpanded] = useState(false);
  const computer = app.computers.find(item => item.id === machine);
  const supported = computer?.capabilities.includes('mailbox');
  if (!supported && !state) return null;
  return <View style={{ gap: 10 }}>
    {supported && app.setMessageDelivery ? <Pressable accessibilityRole="button" disabled={state?.pending}
      onPress={() => { void app.setMessageDelivery?.(machine, !state?.on).catch(() => Alert.alert('Message delivery could not be changed', 'Connect this computer and retry.')); }}>
      <Text style={{ color: c.accent }}>{state?.pending ? 'Registering message delivery…' : state?.on ? 'Turn off message delivery' : 'Turn on message delivery'}</Text>
    </Pressable> : null}
    {state?.error ? <Text style={{ color: c.accent }}>{state.error}</Text> : null}
    {state?.syncedAt ? <Text style={{ color: c.muted }}>Last synced {new Date(state.syncedAt).toLocaleString()}</Text> : null}
    {state ? <Pressable accessibilityRole="button" onPress={() => setExpanded(!expanded)}>
      <Text style={{ color: c.text }}>{expanded ? 'Hide' : 'Show'} saved messages ({state.messages.length})</Text>
    </Pressable> : null}
    {expanded ? state?.messages.map(row => <View key={row.key} style={{ gap: 4 }}>
      {row.message ? <>
        <Text style={{ color: c.muted }}>{row.message.title ?? row.message.conversation} · {row.message.at} · {row.message.kind}</Text>
        <Text selectable style={{ color: c.text }}>{row.message.kind === 'gap' ? `Message unavailable. ${row.message.text}` : row.message.text}</Text>
      </> : <Text style={{ color: c.accent }}>{row.notice}</Text>}
    </View>) : null}
    {expanded && state?.fallback ? <View style={{ gap: 8 }}>
      <Text style={{ color: c.muted }}>Earlier cache · incomplete, read-only. This does not confirm delivery.</Text>
      {state.fallback.chat?.messages.map((message, index) => <Text key={`chat:${index}`} selectable style={{ color: c.text }}>{message.text}</Text>)}
      {state.fallback.screens.map(screen => <View key={screen.session.pane}>
        <Text style={{ color: c.muted }}>{screen.session.title}</Text>
        {screen.transcript?.entries.map(entry => <Text key={entry.id} selectable style={{ color: c.text }}>{entry.text}</Text>)}
      </View>)}
    </View> : null}
  </View>;
}
