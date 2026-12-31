// GitHub returns from an install or authorization to /onboarding only. This
// remembers, in this tab, that the user left from the "Add project" dialog.
const KEY = "antline.add-project";

type Store = Pick<Storage, "getItem" | "setItem" | "removeItem">;

/** The URL of the Project page with the dialog open. */
export function addPath(installRequested: boolean): string {
  return `/project?add=1${installRequested ? "&install=requested" : ""}`;
}

export const rememberAdd = (store: Store = sessionStorage) => store.setItem(KEY, "1");
export const forgetAdd = (store: Store = sessionStorage) => store.removeItem(KEY);
export const addPending = (store: Store = sessionStorage) => store.getItem(KEY) !== null;
