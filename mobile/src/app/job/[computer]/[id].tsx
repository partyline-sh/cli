import { useLocalSearchParams } from "expo-router";
import { JobDetailsScreen } from "../../../ui/JobsScreen";
export default function JobRoute() {
  const { computer, id } = useLocalSearchParams<{
    computer: string;
    id: string;
  }>();
  return (
    <JobDetailsScreen key={`${computer}:${id}`} computer={computer} id={id} />
  );
}
