import { useEffect, useState } from "react";
import { router } from "expo-router";
import {
  KeyboardAvoidingView,
  Platform,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  TextInput,
  View,
} from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";
import {
  usePartyline,
  type LoopConfirmation,
  type LoopConfig,
  type LoopEditDraft,
  type LoopEditView,
} from "../runtime";
import { ControlDelivery } from "./ControlDelivery";
import { c } from "./theme";
import { ScreenTabs } from "./ScreenTabs";
import { ChoiceField } from "./ChoiceField";
const configText = (config?: LoopConfig) =>
  config
    ? [
        config.builder
          ? "Builder: " +
            (Array.isArray(config.builder)
              ? config.builder.join(" → ")
              : config.builder)
          : "",
        ...config.reviewers.map(
          (slot, i) => `Reviewer ${i + 1}: ${slot.join(" → ")}`,
        ),
        `Failover: ${config.failover ? "On" : "Off"}`,
        config.disputes === "arbiter"
          ? "Arbiter: " + config.arbiter
          : "Disputes: Ask me",
      ]
        .filter(Boolean)
        .join("\n")
    : "";

export function LoopEditScreen({
  computer,
  id,
}: {
  computer: string;
  id: string;
}) {
  const app = usePartyline(),
    host = app.computers.find((h) => h.id === computer);
  const [original, setOriginal] = useState<LoopEditView>(),
    [draft, setDraft] = useState<LoopEditDraft>(),
    [confirmation, setConfirmation] = useState<LoopConfirmation>();
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [saving, setSaving] = useState(false);
  const delivery = [...app.deliveries]
    .reverse()
    .find((d) => d.computerId === computer && d.pane === `loop:${id}`);
  const connected = host?.connection === "connected",
    supported = host?.capabilities.includes("loop_edit");
  const refused =
    saving &&
    (delivery?.status === "refused" || delivery?.status === "not-sent");
  const blocked =
    busy ||
    !connected ||
    (saving && !refused) ||
    delivery?.status === "waiting" ||
    delivery?.status === "unknown";
  const read = app.readLoop;
  useEffect(() => {
    let canceled = false;
    if (!connected || !supported || original) return;
    void read(computer, id)
      .then((detail) => {
        if (canceled) return;
        if (!detail.edit)
          throw Error("This loop is no longer waiting or queued.");
        setOriginal(detail.edit);
        setDraft({ brief: detail.edit.brief, config: detail.edit.config });
      })
      .catch((e) => {
        if (!canceled) setError(String(e));
      });
    return () => {
      canceled = true;
    };
  }, [computer, id, read, connected, supported, original]);
  useEffect(() => {
    if (saving && delivery?.status === "confirmed") router.back();
  }, [delivery, saving]);

  const review = async () => {
    if (!draft || !original) return;
    setBusy(true);
    setError("");
    try {
      const next = await app.prepareLoopAction(computer, id, "edit");
      if (next.detail.edit?.fingerprint !== original.fingerprint)
        throw Error(
          "The loop changed. Go back and reopen the editor; your changes have not been saved.",
        );
      setConfirmation(next);
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  };
  const save = async () => {
    if (!draft || !confirmation) return;
    setBusy(true);
    setError("");
    try {
      // Editing only creates an unapproved draft. Existing approval actions still
      // require their own human-entered confirmation code before execution.
      const result = await app.confirmLoopAction(
        computer,
        id,
        confirmation,
        confirmation.code,
        "",
        draft,
      );
      if (result.status === "refused" || result.status === "not-sent")
        throw Error(result.reason || "Changes were not saved.");
      if (result.status === "confirmed") router.back();
      else setSaving(true);
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  };
  const config = (patch: Partial<LoopEditDraft["config"]>) =>
    setDraft((d) => d && { ...d, config: { ...d.config, ...patch } });
  const builders = draft?.config.builder;
  const builder = Array.isArray(builders)
    ? builders.join(" → ")
    : builders || "";
  return (
    <SafeAreaView edges={["top"]} style={s.screen}>
      <KeyboardAvoidingView
        style={s.flex}
        behavior={Platform.OS === "ios" ? "padding" : "height"}
      >
        {!draft ? (
          <View style={s.header}>
            <Pressable
              accessibilityRole="button"
              disabled={busy || saving}
              onPress={() => router.back()}
            >
              <Text style={s.action}>‹ Loops</Text>
            </Pressable>
            <Text style={s.heading}>
              {confirmation ? "Review changes" : "Edit loop"}
            </Text>
          </View>
        ) : null}
        <ScrollView
          keyboardShouldPersistTaps="handled"
          contentContainerStyle={s.content}
        >
          {!connected && draft ? (
            <Text style={s.warning}>
              Offline. Your draft is kept here; reconnect before saving.
            </Text>
          ) : null}
          {error || refused ? (
            <Text accessibilityLiveRegion="assertive" style={s.warning}>
              {error || delivery?.reason || "Changes were not saved."}
            </Text>
          ) : null}
          {!supported ? (
            <Text style={s.muted}>
              Update Partyline on this computer for loop editing.
            </Text>
          ) : !draft ? (
            <Text style={s.muted}>
              {connected
                ? "Loading the current brief and settings…"
                : "Connect this computer to edit the loop."}
            </Text>
          ) : (
            <View style={s.panel}>
              <View style={s.row}>
                <Text style={s.muted}>{id}</Text>
                <Text style={s.badge}>
                  {original?.state === "planned" ? "Queued" : "Waiting"}
                </Text>
              </View>
              <Text style={s.title}>
                {original?.state === "planned"
                  ? "Edit queued step"
                  : "Edit waiting loop"}
              </Text>
              <Text style={s.muted}>
                {original?.brief.split("\n")[0].replace(/^#\s+/, "")}
              </Text>
              {original?.wholeBatch ? (
                <Text style={s.muted}>
                  First step brief; these settings apply to the unstarted batch.
                </Text>
              ) : null}
              {confirmation ? (
                <>
                  <Text style={s.label}>Previous brief</Text>
                  <Text selectable style={s.body}>
                    {original?.brief}
                  </Text>
                  <Text style={s.label}>Proposed brief</Text>
                  <Text selectable style={s.body}>
                    {draft.brief}
                  </Text>
                  <Text style={s.label}>Previous settings</Text>
                  <Text style={s.body}>{configText(original?.config)}</Text>
                  <Text style={s.label}>Proposed settings</Text>
                  <Text style={s.body}>{configText(draft.config)}</Text>
                </>
              ) : (
                <>
                  <Text style={s.label}>Brief</Text>
                  <TextInput
                    accessibilityLabel="Brief"
                    multiline
                    editable={!blocked}
                    value={draft.brief}
                    onChangeText={(brief) => setDraft({ ...draft, brief })}
                    maxLength={65536}
                    style={[s.input, s.brief]}
                  />
                  {builder ? (
                    <>
                      <Text style={s.label}>Builder</Text>
                      <TextInput
                        accessibilityLabel="Builder models"
                        editable={!blocked}
                        value={builder}
                        onChangeText={(value) =>
                          config({
                            builder: value
                              .split("→")
                              .map((x) => x.trim())
                              .filter(Boolean),
                          })
                        }
                        autoCapitalize="none"
                        autoCorrect={false}
                        style={s.input}
                      />
                    </>
                  ) : null}
                  {draft.config.reviewers.map((slot, index) => (
                    <View key={index}>
                      <Text style={s.label}>Reviewer {index + 1}</Text>
                      <TextInput
                        accessibilityLabel={`Reviewer ${index + 1} models`}
                        editable={!blocked}
                        value={slot.join(" → ")}
                        onChangeText={(value) =>
                          config({
                            reviewers: draft.config.reviewers.map((row, i) =>
                              i === index
                                ? value
                                    .split("→")
                                    .map((x) => x.trim())
                                    .filter(Boolean)
                                : row,
                            ),
                          })
                        }
                        autoCapitalize="none"
                        autoCorrect={false}
                        style={s.input}
                      />
                    </View>
                  ))}
                  <Text style={s.label}>Failover</Text>
                  <ChoiceField
                    label="Failover"
                    disabled={blocked}
                    value={draft.config.failover ? "On" : "Off"}
                    choices={[
                      { value: "on", label: "On" },
                      { value: "off", label: "Off" },
                    ]}
                    onChange={(value) => config({ failover: value === "on" })}
                  />
                  <Text style={s.label}>Disputes</Text>
                  <ChoiceField
                    label="Disputes"
                    disabled={blocked}
                    value={
                      draft.config.disputes === "arbiter" ? "Arbiter" : "Ask me"
                    }
                    choices={[
                      { value: "ask", label: "Ask me" },
                      { value: "arbiter", label: "Arbiter" },
                    ]}
                    onChange={(disputes) => config({ disputes })}
                  />
                  {draft.config.disputes === "arbiter" ? (
                    <TextInput
                      accessibilityLabel="Arbiter model"
                      editable={!blocked}
                      value={draft.config.arbiter || ""}
                      onChangeText={(arbiter) => config({ arbiter })}
                      autoCapitalize="none"
                      autoCorrect={false}
                      style={s.input}
                    />
                  ) : null}
                </>
              )}
              <Text style={s.notice}>
                Changed work needs approval before it starts. Saving keeps this
                loop waiting or queued.
              </Text>
              <ControlDelivery
                delivery={
                  saving ||
                  delivery?.status === "unknown" ||
                  delivery?.status === "waiting"
                    ? delivery
                    : undefined
                }
              />
            </View>
          )}
        </ScrollView>
        {draft ? (
          <View style={s.footer}>
            <Pressable
              accessibilityRole="button"
              disabled={busy || (saving && !refused)}
              onPress={() => {
                if (confirmation) {
                  setConfirmation(undefined);
                  setSaving(false);
                } else router.back();
              }}
              style={s.cancel}
            >
              <Text style={s.body}>{confirmation ? "Back" : "Cancel"}</Text>
            </Pressable>
            <Pressable
              accessibilityRole="button"
              disabled={blocked || !draft.brief.trim()}
              onPress={() => {
                void (confirmation ? save() : review());
              }}
              style={[s.primary, blocked && s.disabled]}
            >
              <Text style={s.primaryText}>
                {saving && !refused
                  ? "Saving…"
                  : confirmation
                    ? "Save edits"
                    : "Review changes"}
              </Text>
            </Pressable>
          </View>
        ) : null}
        <ScreenTabs active="loops" />
      </KeyboardAvoidingView>
    </SafeAreaView>
  );
}
const s = StyleSheet.create({
  screen: { flex: 1, backgroundColor: c.ground },
  flex: { flex: 1 },
  header: {
    padding: 16,
    flexDirection: "row",
    justifyContent: "space-between",
  },
  content: { padding: 20, gap: 14 },
  panel: {
    backgroundColor: c.surface,
    borderColor: c.line,
    borderWidth: 1,
    borderRadius: 10,
    padding: 16,
    gap: 12,
  },
  row: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: 10,
  },
  heading: { color: c.text, fontSize: 16, fontWeight: "600" },
  title: { color: c.text, fontSize: 23, fontWeight: "700" },
  body: { color: c.text, fontSize: 14, lineHeight: 22 },
  label: { color: c.muted, fontSize: 13, marginTop: 10 },
  muted: { color: c.muted, fontSize: 13 },
  badge: {
    color: c.muted,
    backgroundColor: c.raised,
    padding: 6,
    fontSize: 12,
  },
  action: { color: c.accent, fontSize: 15 },
  warning: { color: c.warn, fontSize: 14 },
  notice: { color: c.warn, fontSize: 13, lineHeight: 20 },
  input: {
    borderWidth: 1,
    borderColor: "#78716c",
    borderRadius: 6,
    padding: 12,
    color: c.text,
    fontSize: 15,
    backgroundColor: c.ground,
  },
  brief: {
    minHeight: 260,
    textAlignVertical: "top",
    fontSize: 14,
    lineHeight: 21,
  },
  choice: { padding: 10, borderWidth: 1, borderColor: c.line, borderRadius: 6 },
  footer: {
    padding: 16,
    flexDirection: "row",
    gap: 12,
    borderTopWidth: 1,
    borderTopColor: c.line,
    backgroundColor: c.surface,
  },
  cancel: {
    padding: 12,
    borderWidth: 1,
    borderColor: c.line,
    borderRadius: 6,
    flex: 1,
    alignItems: "center",
  },
  primary: {
    padding: 12,
    backgroundColor: c.accent,
    borderRadius: 6,
    flex: 2,
    alignItems: "center",
  },
  primaryText: { color: c.ground, fontSize: 15, fontWeight: "600" },
  disabled: { opacity: 0.4 },
});
