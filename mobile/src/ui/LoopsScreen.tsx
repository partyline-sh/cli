import { LoopProgress } from "./LoopProgress";
import { useState } from "react";
import { router } from "expo-router";
import { Pressable, ScrollView, StyleSheet, Text, View } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";
import { usePartyline, type LoopItem } from "../runtime";
import { Empty } from "./parts";
import { c, mono } from "./theme";

// The board's own column names, in the order work moves. A column the board adds later is kept,
// after these, rather than its cards dropped.
const order = ["Needs you", "Planned", "In progress", "In review", "Done"];

const pendingLoopDecision = (state: string) =>
  state === "awaiting_approval" || state === "awaiting_you";

function Card({ l, connected }: { l: LoopItem; connected: boolean }) {
  const app = usePartyline();
  const open = () =>
    router.push({
      pathname: "/loop/[computer]/[id]",
      params: { computer: l.computerId, id: l.id },
    });
  const editable =
    l.editable &&
    app.computers.some(
      (h) => h.id === l.computerId && h.capabilities.includes("loop_edit"),
    );
  const status =
    l.section === "Planned"
      ? "Queued"
      : l.state === "pr_ready"
        ? "Loop complete"
        : l.state === "failed"
          ? "Failed"
          : l.state === "stopped"
            ? "Stopped"
            : l.section === "Needs you"
              ? "Needs you"
              : l.state.replaceAll("_", " ");
  const colour =
    l.state === "pr_ready"
      ? c.ok
      : l.state === "failed"
        ? "#ef4444"
        : l.section === "Needs you"
          ? c.warn
          : c.muted;
  return (
    <View style={s.card}>
      <Pressable
        accessible
        accessibilityRole="button"
        accessibilityLabel={`${l.title}, ${l.state}`}
        accessibilityHint={
          l.id ? "Open loop details" : "Details are not available for this card"
        }
        disabled={!l.id}
        onPress={open}
      >
        <View style={s.top}>
          <Text numberOfLines={1} style={s.id}>
            {l.id}
          </Text>
          <Text style={[s.badge, { color: colour }]}>{status}</Text>
        </View>
        <Text style={s.title}>{l.title}</Text>
        <Text style={s.metaText}>{l.repo}</Text>
        <Text style={s.metaText}>
          {l.batch || `Round ${l.round ?? 0}`}
          {l.pr
            ? ` · PR #${l.pr}${l.prState === "merged" ? " · Merged" : ""}`
            : ""}
        </Text>
        {l.section !== "Done" && l.section !== "Planned" ? (
          <LoopProgress loop={l} connected={connected} compact />
        ) : null}
      </Pressable>
      <View style={s.top}>
        <Pressable
          accessibilityRole="button"
          accessibilityLabel={`View ${l.title}`}
          onPress={open}
        >
          <Text style={s.open}>{l.state === "awaiting_approval" ? "Review approval ›" : l.state === "awaiting_you" ? "Review finding ›" : "View brief and results ›"}</Text>
        </Pressable>
        {editable ? (
          <Pressable
            accessibilityRole="button"
            accessibilityLabel={`Edit ${l.title}`}
            disabled={!connected}
            onPress={() =>
              router.push({
                pathname: "/loop/[computer]/edit/[id]",
                params: { computer: l.computerId, id: l.id },
              })
            }
          >
            <Text style={[s.open, !connected && s.metaText]}>Edit</Text>
          </Pressable>
        ) : null}
      </View>
    </View>
  );
}

/** Select any combination of board stages; live card updates retain that selection. */
export function LoopsScreen() {
  const app = usePartyline();
  const [picked, setPicked] = useState<readonly string[] | "all" | undefined>();
  const [approvalsOnly, setApprovalsOnly] = useState(false);
  const approvals = app.loops.filter(l => pendingLoopDecision(l.state) &&
    app.computers.some(h => h.id === l.computerId && h.connection === "connected"));
  const sections = [
    ...order,
    ...[
      ...new Set([
        ...app.loops.map((l) => l.section),
        ...(picked === "all" ? [] : (picked ?? [])),
      ]),
    ].filter((x) => !order.includes(x)),
  ];
  const counts = (x: string) => app.loops.filter((l) => l.section === x).length;
  const first = sections.find((x) => counts(x) > 0) ?? "In progress";
  const selected = picked === "all" ? sections : (picked ?? [first]);
  const all = sections.every((x) => selected.includes(x));
  const groups = approvalsOnly ? [{ section: "Approvals", cards: approvals }] : sections
    .filter((x) => selected.includes(x))
    .map((section) => ({
      section,
      cards: app.loops.filter((l) => l.section === section),
    }));
  const count = groups.reduce((n, group) => n + group.cards.length, 0);
  const toggle = (section: string) =>
    setPicked((previous) => {
      const current = previous === "all" ? sections : (previous ?? [first]);
      return current.includes(section)
        ? current.filter((x) => x !== section)
        : [...current, section];
    });
  return (
    <SafeAreaView edges={["top"]} style={s.screen}>
      <View
        style={{ paddingHorizontal: 20, paddingTop: 20, paddingBottom: 16 }}
      >
        <Text
          accessibilityRole="header"
          style={{
            color: c.text,
            fontSize: 30,
            fontWeight: "700",
            letterSpacing: -0.7,
          }}
        >
          Loops
        </Text>
        <Text style={{ color: c.muted, fontSize: 13, marginTop: 4 }}>
          {app.computers.length === 1
            ? app.computers[0].name
            : `${app.computers.length} computers`}
        </Text>
      </View>
      <View style={s.stats}>
        <Pressable accessibilityRole="button" accessibilityState={{ selected: approvalsOnly }}
          accessibilityLabel={`Approvals, ${approvals.length} pending`} style={[s.stat, approvalsOnly && s.chipOn]}
          onPress={() => setApprovalsOnly(value => !value)}>
          <Text style={s.statLabel}>APPROVALS ›</Text><Text style={s.statValue}>{approvals.length}</Text>
        </Pressable>
        {[
          ["QUEUED", counts("Planned")],
          ["FINISHED", counts("Done")],
        ].map(([label, value]) => (
          <View key={label} style={s.stat}>
            <Text style={s.statLabel}>{label}</Text>
            <Text style={s.statValue}>{value}</Text>
          </View>
        ))}
      </View>
      <ScrollView
        horizontal
        showsHorizontalScrollIndicator={false}
        style={{ flexGrow: 0 }}
        contentContainerStyle={s.chips}
      >
        <Pressable
          accessibilityRole="checkbox"
          accessibilityLabel="All stages"
          accessibilityState={{
            checked: approvalsOnly ? false : all ? true : selected.length ? "mixed" : false,
          }}
          onPress={() => { setPicked(!approvalsOnly && all ? [] : "all"); setApprovalsOnly(false); }}
          style={[s.chip, !approvalsOnly && all && s.chipOn]}
        >
          <Text style={[s.chipText, !approvalsOnly && all && { color: c.accent }]}>All</Text>
        </Pressable>
        {sections.map((x) => (
          <Pressable
            key={x}
            accessibilityRole="checkbox"
            accessibilityLabel={x}
            accessibilityState={{ checked: !approvalsOnly && selected.includes(x) }}
            onPress={() => { if (approvalsOnly) setPicked([x]); else toggle(x); setApprovalsOnly(false); }}
            style={[s.chip, !approvalsOnly && selected.includes(x) && s.chipOn]}
          >
            <Text
              style={[s.chipText, !approvalsOnly && selected.includes(x) && { color: c.accent }]}
            >{`${!approvalsOnly && selected.includes(x) ? "✓ " : ""}${x} ${counts(x)}`}</Text>
          </Pressable>
        ))}
      </ScrollView>
      <ScrollView contentContainerStyle={s.list}>
        {count ? (
          groups
            .filter((group) => group.cards.length)
            .map((group) => (
              <View key={group.section} style={s.group}>
                {selected.length > 1 ? (
                  <Text
                    style={s.heading}
                  >{`${group.section} · ${group.cards.length}`}</Text>
                ) : null}
                {group.cards.map((l, i) => (
                  <Card
                    key={
                      l.id
                        ? `${l.computerId}:${l.id}`
                        : `${l.computerId}:${l.section}:${i}:${l.title}`
                    }
                    l={l}
                    connected={app.computers.some(
                      (k) =>
                        k.id === l.computerId && k.connection === "connected",
                    )}
                  />
                ))}
              </View>
            ))
        ) : (
          <Empty>
            {approvalsOnly ? "No pending approvals on connected computers." : !selected.length
              ? "Select one or more stages."
              : app.loops.length
                ? "No loops in the selected stages."
                : "No loops on your computers."}
          </Empty>
        )}
      </ScrollView>
    </SafeAreaView>
  );
}

const s = StyleSheet.create({
  stats: {
    flexDirection: "row",
    gap: 8,
    paddingHorizontal: 20,
    marginBottom: 18,
  },
  stat: {
    flex: 1,
    borderWidth: 1,
    borderColor: c.line,
    borderRadius: 9,
    backgroundColor: c.surface,
    padding: 12,
    gap: 8,
  },
  statLabel: { color: c.muted, fontSize: 11 },
  statValue: { color: c.text, fontSize: 21, fontWeight: "600" },
  badge: {
    fontSize: 12,
    paddingVertical: 4,
    paddingHorizontal: 8,
    backgroundColor: c.raised,
  },

  screen: { flex: 1, backgroundColor: c.ground },
  chips: {
    flexDirection: "row",
    gap: 6,
    paddingHorizontal: 20,
    paddingBottom: 16,
  },
  chip: {
    borderRadius: 6,
    borderWidth: 1,
    borderColor: c.line,
    paddingHorizontal: 10,
    minHeight: 34,
    justifyContent: "center",
    backgroundColor: c.raised,
  },
  chipOn: { borderColor: c.accent },
  chipText: { color: c.muted, fontSize: 12, fontWeight: "600" },
  list: { paddingHorizontal: 20, paddingBottom: 16, gap: 10 },
  group: { gap: 10 },
  heading: { color: c.muted, fontSize: 12, fontWeight: "600", marginTop: 4 },
  card: {
    backgroundColor: c.surface,
    borderRadius: 10,
    borderWidth: 1,
    borderColor: c.line,
    padding: 16,
    gap: 10,
  },
  top: { flexDirection: "row", justifyContent: "space-between", gap: 8 },
  id: { color: c.muted, fontFamily: mono, fontSize: 12, flexShrink: 1 },
  pips: { color: c.claude, fontFamily: mono, fontSize: 12, letterSpacing: 1 },
  open: { color: c.accent, fontSize: 12, marginTop: 2 },
  title: {
    color: c.text,
    fontSize: 16,
    fontWeight: "700",
    lineHeight: 23,
    marginVertical: 12,
  },
  meta: { flexDirection: "row", flexWrap: "wrap", gap: 10 },
  metaText: { color: c.muted, fontSize: 12 },
  detail: { flexBasis: "100%" },
});
