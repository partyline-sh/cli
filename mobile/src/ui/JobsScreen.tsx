import { useEffect, useState } from "react";
import { router } from "expo-router";
import { Pressable, ScrollView, StyleSheet, Text, View } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";
import { usePartyline, type JobItem, type JobRun } from "../runtime";
import { LargeTitle } from "./parts";
import { ChatMarkdown } from "./ChatMarkdown";
import { c, age } from "./theme";

const date = (value?: string, tz?: string) => {
  if (!value || value.startsWith("0001-")) return "Not scheduled";
  try {
    return new Date(value).toLocaleString(undefined, {
      month: "short",
      day: "numeric",
      hour: "numeric",
      minute: "2-digit",
      ...(tz ? { timeZone: tz } : {}),
    });
  } catch {
    // Go accepts host-local and legacy zone names that Intl may not support.
    return value;
  }
};
function Run({ run }: { run: JobRun }) {
  return (
    <View style={s.panel}>
      <View style={s.row}>
        <Text style={s.title}>{run.state}</Text>
        <Text style={s.badge}>{run.delivery}</Text>
      </View>
      <Text style={s.muted}>
        {date(run.started)}
        {run.phase ? ` · ${run.phase}` : ""}
      </Text>
      {run.summary ? (
        <Text selectable style={s.body}>
          {run.summary}
        </Text>
      ) : null}
    </View>
  );
}
export function JobsScreen() {
  const app = usePartyline();
  return (
    <SafeAreaView edges={["top"]} style={s.screen}>
      <LargeTitle>Jobs</LargeTitle>
      <ScrollView contentContainerStyle={s.content}>
        {app.computers.length === 0 ? (
          <Text style={s.muted}>Pair a computer to view its jobs.</Text>
        ) : null}
        {app.computers.map((host) => {
          const rows = (app.jobs ?? []).filter((j) => j.computerId === host.id),
            sync = app.jobsSync?.[host.id],
            connected = host.connection === "connected";
          return (
            <View key={host.id} style={s.group}>
              <View style={s.row}>
                <Text style={s.heading}>{host.name}</Text>
                <Text style={s.muted}>
                  {connected ? "Connected" : "Offline"}
                </Text>
              </View>
              {sync?.error ? <Text style={s.warning}>{sync.error}</Text> : null}
              {!connected ? (
                <Text style={s.warning}>
                  Saved view
                  {sync ? ` · received ${age(sync.receivedAt)} ago` : ""}.
                  Connect this computer for current status.
                </Text>
              ) : null}
              {connected && !host.capabilities.includes("jobs") ? (
                <Text style={s.muted}>
                  Update Partyline on this computer to view jobs.
                </Text>
              ) : connected && !sync ? (
                <Text style={s.muted}>Loading jobs…</Text>
              ) : sync && rows.length === 0 ? (
                <Text style={s.muted}>No jobs on this computer.</Text>
              ) : null}
              {rows.map((job) => (
                <Pressable
                  key={job.id}
                  accessibilityRole="button"
                  accessibilityLabel={`View job ${job.name}`}
                  onPress={() =>
                    router.push({
                      pathname: "/job/[computer]/[id]",
                      params: { computer: host.id, id: job.id },
                    })
                  }
                  style={s.panel}
                >
                  <View style={s.row}>
                    <Text style={s.title}>
                      {job.name || "Job configuration"}
                    </Text>
                    <Text
                      style={[s.badge, { color: job.approved ? c.ok : c.warn }]}
                    >
                      {job.paused
                        ? "Paused"
                        : job.approved
                          ? "Approved"
                          : "Needs approval"}
                    </Text>
                  </View>
                  <Text style={s.muted}>{job.repo}</Text>
                  {job.description ? (
                    <Text style={s.body}>{job.description}</Text>
                  ) : null}
                  <Text style={s.muted}>
                    {job.schedule} · {job.tz}
                  </Text>
                  <Text style={s.body}>
                    Next: {job.paused ? "Paused" : date(job.next, job.tz)}
                  </Text>
                  {job.active ? (
                    <Text style={s.action}>
                      {job.active.state} · {job.active.phase || "Starting"}
                    </Text>
                  ) : job.last ? (
                    <Text style={s.muted}>
                      Last: {job.last.state} · {job.last.delivery}
                    </Text>
                  ) : (
                    <Text style={s.muted}>No runs yet</Text>
                  )}
                  {job.problems?.map((problem) => (
                    <Text key={problem} style={s.warning}>
                      {problem}
                    </Text>
                  ))}
                  <Text style={s.action}>View progress and history ›</Text>
                </Pressable>
              ))}
              {sync?.limited ? (
                <Text style={s.warning}>
                  This job list is limited. View the remaining jobs on this
                  computer.
                </Text>
              ) : null}
            </View>
          );
        })}
      </ScrollView>
    </SafeAreaView>
  );
}
export function JobDetailsScreen({
  computer,
  id,
}: {
  computer: string;
  id: string;
}) {
  const app = usePartyline(),
    host = app.computers.find((h) => h.id === computer),
    job = (app.jobs ?? []).find(
      (j) => j.computerId === computer && j.id === id,
    );
  const [runs, setRuns] = useState<JobRun[]>([]),
    [more, setMore] = useState(false),
    [artifact, setArtifact] = useState<{ name: string; content: string }>(),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [refresh, setRefresh] = useState(0);
  const connected = host?.connection === "connected",
    read = app.readJob;
  useEffect(() => {
    let canceled = false;
    if (!connected || !read) return;
    void read(computer, id)
      .then((value) => {
        if (!canceled) {
          setRuns(value.runs);
          setMore(value.more);
          setError("");
        }
      })
      .catch((e) => {
        if (!canceled) setError(String(e));
      })
      .finally(() => {
        if (!canceled) setBusy(false);
      });
    return () => {
      canceled = true;
    };
  }, [
    computer,
    id,
    connected,
    read,
    refresh,
    job?.last?.id,
    job?.last?.state,
    job?.last?.delivery,
  ]);
  const open = async (run: string, index: number) => {
    if (!app.readJobArtifact) return;
    setBusy(true);
    setError("");
    try {
      setArtifact(await app.readJobArtifact(computer, id, run, index));
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <SafeAreaView style={s.screen}>
      <View style={[s.row, { padding: 16 }]}>
        <Pressable
          accessibilityRole="button"
          onPress={() => (artifact ? setArtifact(undefined) : router.back())}
        >
          <Text style={s.action}>‹ {artifact ? "Job" : "Jobs"}</Text>
        </Pressable>
        <Pressable
          accessibilityRole="button"
          disabled={!connected || busy}
          onPress={() => setRefresh((n) => n + 1)}
        >
          <Text style={s.action}>{busy ? "Loading…" : "Refresh"}</Text>
        </Pressable>
      </View>
      <ScrollView contentContainerStyle={s.content}>
        <Text style={s.heading}>{artifact?.name || job?.name || "Job"}</Text>
        <Text style={s.muted}>{host?.name}</Text>
        {!connected ? (
          <Text style={s.warning}>
            Offline. Displayed results may be out of date.
          </Text>
        ) : null}
        {error ? (
          <Text accessibilityLiveRegion="assertive" style={s.warning}>
            {error}
          </Text>
        ) : null}
        {artifact ? (
          <View style={s.panel}>
            <ChatMarkdown text={artifact.content} />
          </View>
        ) : (
          <>
            {job ? (
              <JobSetup job={job} />
            ) : (
              <Text style={s.muted}>
                This job is no longer in the latest list.
              </Text>
            )}
            {job?.active ? (
              <>
                <Text style={s.title}>Live progress</Text>
                <Run run={job.active} />
              </>
            ) : null}
            <Text style={s.title}>Run history</Text>
            {runs.length === 0 ? (
              <Text style={s.muted}>
                {busy ? "Loading history…" : "No saved runs loaded."}
              </Text>
            ) : null}
            {runs.map((run) => (
              <View key={run.id}>
                <Run run={run} />
                {run.artifacts.map((name, index) => (
                  <Pressable
                    key={`${name}:${index}`}
                    accessibilityRole="button"
                    disabled={!connected || busy}
                    onPress={() => {
                      void open(run.id, index);
                    }}
                    style={s.artifact}
                  >
                    <Text style={s.action}>{name} ›</Text>
                  </Pressable>
                ))}
              </View>
            ))}
            {more ? (
              <Text style={s.muted}>
                Showing the most recent 20 runs. Older history remains on the
                computer.
              </Text>
            ) : null}
          </>
        )}
      </ScrollView>
    </SafeAreaView>
  );
}
function JobSetup({ job }: { job: JobItem }) {
  return (
    <View style={s.panel}>
      <Text style={s.muted}>{job.repo}</Text>
      <Text style={s.body}>
        {job.schedule} · {job.tz}
      </Text>
      <Text style={s.body}>
        Next: {job.paused ? "Paused" : date(job.next, job.tz)}
      </Text>
      <Text style={s.badge}>
        {job.approved
          ? "Approved on this computer"
          : "Needs approval on this computer"}
      </Text>
      {job.description ? <Text style={s.body}>{job.description}</Text> : null}
    </View>
  );
}
const s = StyleSheet.create({
  screen: { flex: 1, backgroundColor: c.ground },
  content: { padding: 20, gap: 16 },
  group: { gap: 12 },
  panel: {
    padding: 16,
    backgroundColor: c.surface,
    borderWidth: 1,
    borderColor: c.line,
    borderRadius: 10,
    gap: 10,
  },
  row: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: 10,
  },
  heading: { color: c.text, fontSize: 24, fontWeight: "700" },
  title: { color: c.text, fontSize: 16, fontWeight: "600" },
  muted: { color: c.muted, fontSize: 13, lineHeight: 20 },
  body: { color: c.text, fontSize: 14, lineHeight: 22 },
  badge: {
    color: c.muted,
    fontSize: 12,
    backgroundColor: c.raised,
    padding: 5,
  },
  action: { color: c.accent, fontSize: 14, paddingVertical: 6 },
  warning: { color: c.warn, fontSize: 13, lineHeight: 20 },
  artifact: { padding: 8 },
});
