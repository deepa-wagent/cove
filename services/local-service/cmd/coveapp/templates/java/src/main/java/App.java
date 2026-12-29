public final class App {
    public static void main(String[] args) {
        Cove.onRun(input -> Cove.query("SELECT ? AS message", new String[]{input}, Cove::finish));
    }
}
