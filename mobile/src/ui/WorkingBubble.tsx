import { Animated, StyleSheet, Text, View } from 'react-native';
import { useSignalMotion } from './motion';
import { c } from './theme';

export function WorkingBubble({ name }: { name: string }) {
  const { value, running } = useSignalMotion(true, 1100);
  return <View accessible accessibilityLabel={name + ' is working'} style={s.bubble}>
    <Text style={s.name}>{name} is working</Text>
    {[0, 1, 2].map(i => <Animated.View key={i} style={[s.dot, { opacity: running ? value.interpolate({
      inputRange: [0, .25, .5, .75, 1], outputRange: [.4, ...[0, 1, 2].map(step => step === i ? 1 : .4), .4],
    }) : .7 }]} />)}
  </View>;
}
const s = StyleSheet.create({
  bubble: { flexDirection: 'row', alignItems: 'center', alignSelf: 'flex-start', gap: 4, paddingVertical: 8, paddingHorizontal: 12, backgroundColor: c.surface, borderRadius: 16 },
  name: { color: c.muted, fontSize: 13, marginRight: 3 },
  dot: { width: 5, height: 5, borderRadius: 3, backgroundColor: c.muted },
});
