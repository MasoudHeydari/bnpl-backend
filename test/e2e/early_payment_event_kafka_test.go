//go:build e2e && development

package e2e_test

import (
	"context"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IBM/sarama"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	adaptermessaging "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging"
	adapterkafka "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/sarama"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
)

const (
	earlyPaymentKafkaPort = "9092/tcp"
	defaultE2EKafkaImage  = "docker.arvancloud.ir/apache/kafka:4.3.1"
)

type earlyPaymentBroker struct {
	addr            string
	inputTopic      string
	quarantineTopic string
	groupID         string
	admin           sarama.ClusterAdmin
	producer        *adapterkafka.Producer
}

func startEarlyPaymentBroker(t *testing.T) earlyPaymentBroker {
	t.Helper()

	image := strings.TrimSpace(os.Getenv("E2E_KAFKA_IMAGE"))
	if image == "" {
		image = defaultE2EKafkaImage
	}

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()

	broker, err := testcontainers.Run(
		ctx,
		image,
		testcontainers.WithEntrypoint("sh", "-c", "exec tail -f /dev/null"),
		testcontainers.WithExposedPorts(earlyPaymentKafkaPort),
		testcontainers.WithHostConfigModifier(bindEarlyPaymentBrokerLoopback),
		testcontainers.WithEnv(map[string]string{
			"KAFKA_NODE_ID":                          "1",
			"KAFKA_PROCESS_ROLES":                    "broker,controller",
			"KAFKA_LISTENERS":                        "PLAINTEXT://:9092,CONTROLLER://:9093",
			"KAFKA_LISTENER_SECURITY_PROTOCOL_MAP":   "CONTROLLER:PLAINTEXT,PLAINTEXT:PLAINTEXT",
			"KAFKA_INTER_BROKER_LISTENER_NAME":       "PLAINTEXT",
			"KAFKA_CONTROLLER_LISTENER_NAMES":        "CONTROLLER",
			"KAFKA_CONTROLLER_QUORUM_VOTERS":         "1@localhost:9093",
			"KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR": "1",
			"KAFKA_OFFSETS_TOPIC_NUM_PARTITIONS":     "1",
			"KAFKA_HEAP_OPTS":                        "-Xms128m -Xmx384m",
			"KAFKA_GROUP_INITIAL_REBALANCE_DELAY_MS": "0",
			"KAFKA_AUTO_CREATE_TOPICS_ENABLE":        "false",
			"KAFKA_LOG_DIRS":                         "/tmp/bnpl-e2e-kafka",
		}),
		testcontainers.WithWaitStrategy(wait.ForMappedPort(earlyPaymentKafkaPort)),
	)
	testcontainers.CleanupContainer(t, broker)
	require.NoError(t, err, "start isolated Kafka container")

	port, err := broker.MappedPort(ctx, earlyPaymentKafkaPort)
	require.NoError(t, err)
	addr := net.JoinHostPort("127.0.0.1", port.Port())

	// Kafka reports this listener in its own broker metadata. Assign it only
	// after Docker reserves a fresh host port; no fixed host port or bridge to
	// the developer's Compose deployment is needed.
	status, _, err := broker.Exec(ctx, []string{
		"sh", "-c",
		`export KAFKA_ADVERTISED_LISTENERS="PLAINTEXT://$1"
nohup /etc/kafka/docker/run </dev/null >/tmp/bnpl-kafka.log 2>&1 &`,
		"start-broker", addr,
	})
	require.NoError(t, err)
	require.Zero(t, status)
	err = wait.ForExec([]string{
		"sh", "-c", `grep -q "Kafka Server started" /tmp/bnpl-kafka.log`,
	}).WithStartupTimeout(90*time.Second).WaitUntilReady(ctx, broker)
	if err != nil {
		_, output, logErr := broker.Exec(ctx, []string{"cat", "/tmp/bnpl-kafka.log"})
		if logErr == nil {
			data, readErr := io.ReadAll(io.LimitReader(output, 8192))
			if readErr == nil {
				t.Logf("Kafka startup log: %s", data)
			}
		}
	}

	require.NoError(t, err, "wait for isolated Kafka listener")

	admin, err := sarama.NewClusterAdmin([]string{addr}, sarama.NewConfig())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, admin.Close()) })

	const inputTopic = "fc-payment-result-e2e"
	const quarantineTopic = "fc-payment-result-e2e-quarantine"
	for _, topic := range []string{inputTopic, quarantineTopic} {
		err = admin.CreateTopic(topic, &sarama.TopicDetail{
			NumPartitions: 1, ReplicationFactor: 1,
		}, false)
		require.NoError(t, err)
	}

	producer, err := adapterkafka.NewProducer(
		[]string{addr},
		true,
		sarama.WaitForAll,
		3,
		"bnpl-early-payment-test-producer",
	)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, producer.Close()) })

	return earlyPaymentBroker{
		addr:            addr,
		inputTopic:      inputTopic,
		quarantineTopic: quarantineTopic,
		groupID:         "bnpl-early-payment-test",
		admin:           admin,
		producer:        producer,
	}
}

func bindEarlyPaymentBrokerLoopback(hostConfig *container.HostConfig) {
	hostConfig.PortBindings = network.PortMap{
		network.MustParsePort(earlyPaymentKafkaPort): {{
			HostIP: netip.MustParseAddr("127.0.0.1"), HostPort: "0",
		}},
	}
}

func (b earlyPaymentBroker) committedOffset(t *testing.T) int64 {
	t.Helper()

	offsets, err := b.admin.ListConsumerGroupOffsets(b.groupID, map[string][]int32{b.inputTopic: {0}})
	require.NoError(t, err)
	block := offsets.GetBlock(b.inputTopic, 0)
	require.NotNil(t, block)
	require.Equal(t, sarama.ErrNoError, block.Err)

	return block.Offset
}

func (b earlyPaymentBroker) assertNoQuarantine(t *testing.T) {
	t.Helper()

	client, err := sarama.NewClient([]string{b.addr}, sarama.NewConfig())
	require.NoError(t, err)
	defer func() { require.NoError(t, client.Close()) }()
	end, err := client.GetOffset(b.quarantineTopic, 0, sarama.OffsetNewest)
	require.NoError(t, err)
	require.Zero(t, end, "the transient missing correlation must never enter quarantine")
}

type earlyPaymentDelivery struct {
	message messaging.Message
	err     error
}

func (b earlyPaymentBroker) subscribe(
	t *testing.T,
	handler messaging.Handler,
	quarantinePublisher ...messaging.Publisher,
) (<-chan earlyPaymentDelivery, func()) {
	t.Helper()

	var publisher messaging.Publisher = b.producer
	if len(quarantinePublisher) > 0 {
		publisher = quarantinePublisher[0]
	}

	subscriber, err := adapterkafka.NewConsumer(
		[]string{b.addr},
		b.groupID,
		[]string{b.inputTopic},
		lognoop.New(),
		adapterkafka.ConsumerConfig{
			ClientID:            "bnpl-early-payment-test-consumer",
			InitialOffset:       adaptermessaging.InitialOffsetOldest,
			RetryInitialBackoff: 10 * time.Millisecond,
			RetryMaxBackoff:     time.Second,
			QuarantineTopic:     b.quarantineTopic,
			QuarantinePublisher: publisher,
		},
	)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	out := make(chan earlyPaymentDelivery, 8)
	done := make(chan error, 1)
	go func() {
		done <- subscriber.Subscribe(ctx, func(ctx context.Context, message messaging.Message) error {
			err := handler(ctx, message)
			select {
			case out <- earlyPaymentDelivery{message: message, err: err}:

			default:
			}

			return err
		})
	}()

	var once sync.Once
	stop := func() {
		t.Helper()

		once.Do(func() {
			cancel()
			select {
			case err := <-done:
				require.ErrorIs(t, err, context.Canceled)

			case <-time.After(25 * time.Second):
				t.Error("Kafka subscriber did not shut down before the deadline")
			}
			require.NoError(t, subscriber.Close())
		})
	}
	t.Cleanup(stop)

	return out, stop
}

func awaitEarlyPaymentDelivery(t *testing.T, deliveries <-chan earlyPaymentDelivery) earlyPaymentDelivery {
	t.Helper()

	select {
	case delivery := <-deliveries:
		return delivery

	case <-time.After(40 * time.Second):
		t.Fatal("Kafka did not invoke the real payment-result consumer before the deadline")
	}

	return earlyPaymentDelivery{}
}
