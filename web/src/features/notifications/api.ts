import { command, request } from "@/lib/request";
import { notificationList } from "@/lib/types";

export const getNotifications = () => request(notificationList, "/notifications");
export const readNotifications = () => command("/notifications/read", { method: "POST" });
