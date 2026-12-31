import { useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import { Camera, ChevronDown, LogOut } from "lucide-react";
import { Avatar, AvatarFallback, AvatarImage, initials } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from "@/components/ui/sheet";
import { ErrorAlert } from "@/components/common";
import { uploadAsset } from "@/features/auth/api";
import { useAuth } from "@/lib/auth";
import { useAction } from "@/lib/hooks";

function UserAvatar() {
  const { user } = useAuth();
  return (
    <Avatar className="size-9">
      {user?.avatar_url && <AvatarImage src={user.avatar_url} alt="" />}
      <AvatarFallback className="bg-brand-soft text-brand-ink">
        {initials(user?.name ?? "?")}
      </AvatarFallback>
    </Avatar>
  );
}

/** The user menu of the top bar. */
export function AccountSheet() {
  const { user, logout, updateProfile } = useAuth();
  const navigate = useNavigate();
  const fileRef = useRef<HTMLInputElement>(null);
  const upload = useAction();
  const [open, setOpen] = useState(false);

  return (
    <Sheet open={open} onOpenChange={setOpen}>
      <SheetTrigger asChild>
        <Button variant="ghost" aria-label="Account" className="h-auto shrink-0 px-1 py-1 sm:px-2">
          <UserAvatar />
          <span className="hidden max-w-40 truncate md:block">{user?.name}</span>
          <ChevronDown className="hidden md:block" aria-hidden />
        </Button>
      </SheetTrigger>
      <SheetContent className="flex flex-col gap-4">
        <SheetHeader>
          <SheetTitle>Account</SheetTitle>
          <SheetDescription>Your profile and session.</SheetDescription>
        </SheetHeader>
        <div className="flex items-center gap-3">
          <UserAvatar />
          <div className="flex min-w-0 flex-col text-sm">
            <span className="truncate font-medium">{user?.name}</span>
            <span className="truncate text-muted-foreground">{user?.email}</span>
          </div>
        </div>
        <ErrorAlert error={upload.error} />
        <Button variant="outline" disabled={upload.busy} onClick={() => fileRef.current?.click()}>
          <Camera aria-hidden />
          {upload.busy ? "Uploading…" : "Change avatar"}
        </Button>
        <input
          ref={fileRef}
          type="file"
          accept=".jpg,.jpeg,.webp,.svg"
          aria-label="Avatar file"
          className="hidden"
          onChange={(e) => {
            const file = e.target.files?.[0];
            e.target.value = "";
            if (!file) return;
            void upload.run(async () => {
              const asset = await uploadAsset("avatar", file);
              await updateProfile({ avatar_key: asset.key });
            });
          }}
        />
        <Button
          variant="outline"
          onClick={() => {
            void logout().then(() => navigate("/login"));
          }}
        >
          <LogOut aria-hidden />
          Sign out
        </Button>
      </SheetContent>
    </Sheet>
  );
}
