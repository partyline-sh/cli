import { router } from "expo-router";
import { Pressable, StyleSheet, Text, View } from "react-native";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { usePartyline, type Tab } from "../runtime";
import { tabIcons } from "./TabBar";
import { useKeyboardVisible } from "./useKeyboardVisible";
import { c } from "./theme";

/** Keep the same navigation available on the full-screen loop editor. */
export function ScreenTabs({ active }: { active: Tab }) {
  const app = usePartyline(),
    insets = useSafeAreaInsets(),
    keyboard = useKeyboardVisible();
  if (keyboard) return null;
  const tabs: readonly [Tab, string, string][] = [
    ["sessions", "index", "Sessions"],
    ["loops", "loops", "Loops"],
    ["jobs", "jobs", "Jobs"],
    ["chat", "chat", "Chat"],
    ["computers", "computers", "Computers"],
  ];
  return (
    <View style={[s.bar, { paddingBottom: Math.max(insets.bottom, 10) }]}>
      {tabs.map(([tab, route, title]) => {
        const color = tab === active ? c.accent : c.faint;
        return (
          <Pressable
            key={tab}
            accessibilityRole="tab"
            accessibilityLabel={title}
            accessibilityState={{ selected: tab === active }}
            onPress={() => {
              app.selectTab(tab);
              router.replace(tab === "sessions" ? "/" : `/${tab}`);
            }}
            style={s.tab}
          >
            {tabIcons[route]?.(color)}
            <Text style={[s.label, { color }]}>{title}</Text>
          </Pressable>
        );
      })}
    </View>
  );
}
const s = StyleSheet.create({
  bar: {
    flexDirection: "row",
    paddingTop: 8,
    paddingHorizontal: 8,
    backgroundColor: c.surface,
    borderTopWidth: StyleSheet.hairlineWidth,
    borderTopColor: c.line,
  },
  tab: { flex: 1, alignItems: "center", gap: 3, minHeight: 44 },
  label: { fontSize: 10, fontWeight: "600" },
});
