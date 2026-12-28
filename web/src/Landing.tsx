import { Link, useNavigate } from "react-router-dom";
import { Composer } from "./Composer";
import { draft } from "./session";
import { Mark, Scene, useTitle } from "./ui";

const CREW = [
  ["Reads your request", "and asks when something important is missing."],
  ["Searches flights", "with real times and fares."],
  ["Compares hotels", "for your dates and your group."],
  ["Checks the weather", "from the forecast, or last year when it is too early for one."],
  ["Finds places to see and eat", "that exist and are near each other."],
  ["Writes the days", "around your arrival, meals and opening days."],
  ["Adds up the costs", "in your currency and against your budget."],
  ["Reviews the plan", "and says what is worth checking."],
] as const;

// Invented for this page, and marked as an example there.
const DAY = [
  ["09:30", "Hagia Sophia", "Go early, before the queue builds up."],
  ["12:30", "Lunch near Sultanahmet", "Vegetarian, a six-minute walk away."],
  ["14:30", "Basilica Cistern", "Cool and dark, good for a warm afternoon."],
  ["19:00", "Dinner by the Galata Bridge", "On the way back to the hotel."],
] as const;

export function Landing() {
  useTitle("");
  const go = useNavigate();
  return (
    <div className="landing">
      <header className="hero">
        <Scene seed="istanbul-morning" scene={1} />
        <div className="hero-bar">
          <span className="brand"><Mark /><span>Roamly AI</span></span>
          <nav aria-label="Account">
            <Link to="/login">Log in</Link>
            <Link to="/signup" className="button">Sign up</Link>
          </nav>
        </div>
        <div className="hero-body">
          <h1>Say where. Get the whole trip.</h1>
          <p>Roamly looks up flights, hotels, weather and places, then writes a day-by-day plan with the costs added up.</p>
          <label className="hidden-label" htmlFor="request">Describe your trip</label>
          <Composer onPlan={(text) => { draft.set(text); go("/signup"); }} />
        </div>
      </header>

      <main>
        <section className="band crew">
          <div>
            <h2>A crew of agents, each with one job</h2>
            <p>One chat answer tends to make things up. Roamly gives each part of the trip to its own agent, lets it search live services, and has code check the result.</p>
          </div>
          <ol>{CREW.map(([what, how]) => <li key={what}><strong>{what}</strong> {how}</li>)}</ol>
        </section>

        <section className="band example">
          <div className="sheet" role="img" aria-label="Example of one day in a plan for Istanbul">
            <div className="sheet-head"><strong>Tue 12 May</strong><span>21°C, 10% rain</span></div>
            <ol>{DAY.map(([time, what, why]) => <li key={time}><time>{time}</time><div><strong>{what}</strong><span>{why}</span></div></li>)}</ol>
            <p className="quiet">Example</p>
          </div>
          <div>
            <h2>A plan you can use on the day</h2>
            <p>Every day has times, addresses and a map. Send it to your calendar, print it, or share a link with the people coming along.</p>
            <h3>Change your mind in words</h3>
            <p>Write “make it cheaper” or “one less museum” and you get a new version. The old one stays, so you can compare them and approve the one you like.</p>
            <h3>Nothing is booked for you</h3>
            <p>Roamly plans and links to its sources. You book where you want, when you are ready.</p>
          </div>
        </section>

        <section className="band last">
          <h2>Where to next?</h2>
          <Link to="/signup" className="button">Plan your first trip</Link>
        </section>
      </main>
      <footer className="foot"><span>Roamly AI</span><Link to="/privacy">Privacy</Link></footer>
    </div>
  );
}
