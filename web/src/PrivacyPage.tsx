import { Link } from "react-router-dom";
import { useSession } from "./session";
import { Mark, useTitle } from "./ui";

export function PrivacyPage() {
  useTitle("Privacy");
  const { user } = useSession();
  return (
    <>
      {!user && <header className="bar"><Link to="/" className="brand"><Mark /><span>Roamly AI</span></Link></header>}
      <main className="narrow prose">
        <h1>Privacy</h1>
        <p>This page says what Roamly saves, who else sees it, and how to remove it.</p>
        <h2>What Roamly saves</h2>
        <ul>
          <li>Your name and email address. With Google sign-in, Google gives Roamly these two and nothing else from your account.</li>
          <li>Your password, only in a scrambled form that cannot be turned back into the password.</li>
          <li>Your trip requests, answers, plans and travel preferences.</li>
          <li>One cookie that keeps you logged in for 14 days. There are no advertising or tracking cookies.</li>
          <li>For a day, scrambled notes of failed log-ins, to stop people from guessing passwords.</li>
        </ul>
        <h2>Who else sees it</h2>
        <ul>
          <li>The text of your request, answers and travel preferences goes to the AI model that writes the plan. The model's provider may be Google, which can use text sent through its free service to improve its products. Leave out anything private.</li>
          <li>The city, dates and number of travellers go to the services that Roamly searches for flights, hotels, places, weather and exchange rates. They do not get your name or email.</li>
          <li>Map pictures come from a map service, which sees your network address when you open a plan with a map.</li>
          <li>If Roamly emails you, a mail service delivers it and sees your address.</li>
          <li>Anyone who has a share link can read that version of the plan. It leaves out your request, budget and email, and you can stop sharing at any time.</li>
        </ul>
        <h2>How to remove it</h2>
        <p>You can delete a trip on its page, and your preferences or your whole account in {user ? <Link to="/settings">Settings</Link> : "Settings"}. Deleting your account removes your trips, plans, preferences and share links within minutes.</p>
      </main>
    </>
  );
}
