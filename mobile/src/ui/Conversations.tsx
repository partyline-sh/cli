import { router } from 'expo-router';
import { usePartyline } from '../runtime';
import { conversations, hasSavedConversations } from '../runtime/mailbox/conversations';
import { Avatar, Group, List, Row } from './parts';
import { Text, View } from 'react-native';
import { age, c } from './theme';
export const openConversation = (computer: string, conversation: string) => router.push({
  pathname: '/conversation/[computer]/[conversation]', params: { computer, conversation },
});
/** A single activity-ordered list, independent of live panes and closed sessions. */
export function Conversations() {
  const app = usePartyline(), rows = conversations(app);
  if (!app.computers.some(computer => hasSavedConversations(app, computer.id))) return null;
  return <View><Group title="Conversations" />
    <List>{rows.map((row, index) => <Row key={JSON.stringify([row.machine, row.id])} last={index === rows.length - 1}
      title={row.title} sub={row.computer} left={<Avatar engine={row.id.split(':')[0]} />}
      label={`${row.title}, ${row.computer}, ${row.unread} unread`} onPress={() => openConversation(row.machine, row.id)}
      right={<View><Text style={{ color: c.muted }}>{age(row.at)}</Text>{row.unread ? <Text style={{ color: c.accent }}>{row.unread} unread</Text> : null}</View>} />)}</List>
    {!rows.length ? <Text style={{ color: c.muted }}>Saved conversations appear here when messages arrive.</Text> : null}
    {app.computers.filter(computer => hasSavedConversations(app, computer.id)).map(computer => {
      const state = app.mailboxes?.[computer.id];
      return <View key={computer.id}>
        {state?.messages.filter(row => !row.message).map(row => <Text key={row.key} style={{ color: c.muted }}>{computer.name}: {row.notice}</Text>)}
        {state?.error ? <Text style={{ color: c.accent }}>{computer.name}: {state.error}</Text> : null}
      </View>;
    })}
  </View>;
}
